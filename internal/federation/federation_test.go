package federation

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/qi-1021/signal-map-server/internal/domain"
)

func TestKeySignAndPull(t *testing.T) {
	keyPath := filepath.Join(t.TempDir(), "instance.key")
	priv, err := LoadOrCreateKey(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(keyPath); err != nil {
		t.Fatal(err)
	}
	snapshot := Snapshot{
		Protocol:    Protocol,
		InstanceID:  "peer-a",
		GeneratedAt: time.Now().UTC(),
		WindowDays:  90,
		Cells: []domain.CellAggregate{{
			H3R9: "8928308280fffff", Carrier: "CMCC", RAT: domain.RATLTE,
			Latitude: 37.7, Longitude: -122.4, N: 1, ContributorN: 1,
			Score: 71, Confidence: 0.8, LastCapturedAt: time.Now().UTC(),
		}},
	}
	body, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	var serverURL string
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/signal-map.json", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(Metadata{
			Protocol:    Protocol,
			InstanceID:  "peer-a",
			PublicKey:   PublicKeyBase64(priv),
			SnapshotURL: serverURL + "/federation/v1/aggregates",
		})
	})
	mux.HandleFunc("/federation/v1/aggregates", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-SM-Federation-Signature", Sign(priv, body))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	serverURL = srv.URL

	got, err := Pull(context.Background(), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if got.InstanceID != "peer-a" || len(got.Cells) != 1 || got.Cells[0].Score != 71 {
		t.Fatalf("unexpected snapshot: %+v", got)
	}
}

func TestVerifyRejectsTampering(t *testing.T) {
	priv, err := LoadOrCreateKey(filepath.Join(t.TempDir(), "instance.key"))
	if err != nil {
		t.Fatal(err)
	}
	body := []byte(`{"hello":"world"}`)
	sig := Sign(priv, body)
	if err := Verify(PublicKeyBase64(priv), sig, body); err != nil {
		t.Fatal(err)
	}
	if err := Verify(PublicKeyBase64(priv), sig, []byte(`{"hello":"tampered"}`)); err == nil {
		t.Fatal("tampered body verified")
	}
}
