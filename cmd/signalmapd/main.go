package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/qi-1021/signal-map-server/internal/api"
	"github.com/qi-1021/signal-map-server/internal/config"
	"github.com/qi-1021/signal-map-server/internal/federation"
	"github.com/qi-1021/signal-map-server/internal/store"
)

func main() {
	mode := "serve"
	if len(os.Args) > 1 {
		mode = os.Args[1]
	}
	cfg := config.Load()
	switch mode {
	case "serve":
		if err := serve(cfg); err != nil {
			log.Fatal(err)
		}
	case "migrate":
		if err := migrate(cfg); err != nil {
			log.Fatal(err)
		}
	case "federate":
		if err := federateOnce(cfg); err != nil {
			log.Fatal(err)
		}
	case "version":
		fmt.Println("signal-map-server dev")
	default:
		log.Fatalf("unknown mode %q; use serve, migrate or version", mode)
	}
}

func openStore(ctx context.Context, cfg config.Config) (store.Store, error) {
	if cfg.DatabaseURL == "" {
		return store.NewMemory(), nil
	}
	return store.NewPostgres(ctx, cfg.DatabaseURL)
}

func serve(cfg config.Config) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	st, err := openStore(ctx, cfg)
	if err != nil {
		return err
	}
	defer st.Close()
	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		return err
	}

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           api.New(cfg, st).Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	if len(cfg.FederationPeers) > 0 {
		go federationLoop(ctx, st, cfg)
	}
	go func() {
		log.Printf("signal-map listening on %s (instance=%s)", cfg.Addr, cfg.InstanceID)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("http server: %v", err)
			stop()
		}
	}()
	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}

func federateOnce(cfg config.Config) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	st, err := openStore(ctx, cfg)
	if err != nil {
		return err
	}
	defer st.Close()
	return syncPeers(ctx, st, cfg)
}

func federationLoop(ctx context.Context, st store.Store, cfg config.Config) {
	ticker := time.NewTicker(cfg.FederationInterval)
	defer ticker.Stop()
	for {
		if err := syncPeers(ctx, st, cfg); err != nil {
			log.Printf("federation sync: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func syncPeers(ctx context.Context, st store.Store, cfg config.Config) error {
	var errs []string
	for _, peer := range cfg.FederationPeers {
		snap, err := federation.Pull(ctx, peer)
		if err != nil {
			errs = append(errs, peer+": "+err.Error())
			continue
		}
		if err := st.ReplaceFederatedAggregates(ctx, snap.InstanceID, snap.Cells); err != nil {
			errs = append(errs, peer+": "+err.Error())
			continue
		}
		log.Printf("federation: imported %d cells from %s (%s)", len(snap.Cells), peer, snap.InstanceID)
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

func migrate(cfg config.Config) error {
	if cfg.DatabaseURL == "" {
		return errors.New("DATABASE_URL is required for migrate")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	if _, err := pool.Exec(ctx, `create table if not exists schema_migrations (
		name text primary key,
		applied_at timestamptz not null default now()
	)`); err != nil {
		return err
	}
	dir := os.Getenv("SIGNAL_MAP_MIGRATIONS_DIR")
	if dir == "" {
		dir = "migrations"
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("read migrations: %w", err)
	}
	var files []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".sql") {
			files = append(files, e.Name())
		}
	}
	sort.Strings(files)
	for _, name := range files {
		var exists bool
		if err := pool.QueryRow(ctx, `select exists(select 1 from schema_migrations where name=$1)`, name).Scan(&exists); err != nil {
			return err
		}
		if exists {
			continue
		}
		sql, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		tx, err := pool.Begin(ctx)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, string(sql)); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("apply %s: %w", name, err)
		}
		if _, err := tx.Exec(ctx, `insert into schema_migrations(name) values($1)`, name); err != nil {
			_ = tx.Rollback(ctx)
			return err
		}
		if err := tx.Commit(ctx); err != nil {
			return err
		}
		log.Printf("applied migration %s", name)
	}
	return nil
}
