package config

import (
	"log"
	"os"
	"strconv"
	"time"
)

type Config struct {
	Addr               string
	DatabaseURL        string
	PublicBaseURL      string
	InstanceID         string
	DataDir            string
	MaxBodyBytes       int64
	RateLimitPerMinute int
	MapWindowDays      int
	MinContributors    int
	SnapshotInterval   time.Duration
}

func Load() Config {
	cfg := Config{
		Addr:               env("SIGNAL_MAP_ADDR", ":8080"),
		DatabaseURL:        env("DATABASE_URL", ""),
		PublicBaseURL:      env("SIGNAL_MAP_PUBLIC_BASE_URL", "http://localhost:8080"),
		InstanceID:         env("SIGNAL_MAP_INSTANCE_ID", "local-dev"),
		DataDir:            env("SIGNAL_MAP_DATA_DIR", "./data"),
		MaxBodyBytes:       envInt64("SIGNAL_MAP_MAX_BODY_BYTES", 2<<20),
		RateLimitPerMinute: int(envInt64("SIGNAL_MAP_RATE_LIMIT", 120)),
		MapWindowDays:      int(envInt64("SIGNAL_MAP_WINDOW_DAYS", 90)),
		MinContributors:    int(envInt64("SIGNAL_MAP_MIN_CONTRIBUTORS", 1)),
		SnapshotInterval:   envDuration("SIGNAL_MAP_SNAPSHOT_INTERVAL", 15*time.Minute),
	}
	if cfg.DatabaseURL == "" {
		log.Println("DATABASE_URL is empty; using in-memory store (development only)")
	}
	return cfg
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func envInt64(key string, fallback int64) int64 {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		log.Printf("invalid %s=%q; using %d", key, v, fallback)
		return fallback
	}
	return n
}

func envDuration(key string, fallback time.Duration) time.Duration {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		log.Printf("invalid %s=%q; using %s", key, v, fallback)
		return fallback
	}
	return d
}
