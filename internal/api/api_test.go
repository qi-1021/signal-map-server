package api

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/qi-1021/signal-map-server/internal/auth"
	"github.com/qi-1021/signal-map-server/internal/config"
	"github.com/qi-1021/signal-map-server/internal/store"
)

func TestRegisterUploadAndMap(t *testing.T) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{
		InstanceID:         "test",
		PublicBaseURL:      "http://example.test",
		MaxBodyBytes:       2 << 20,
		MapWindowDays:      90,
		MinContributors:    1,
		SnapshotInterval:   time.Minute,
		RateLimitPerMinute: 120,
	}
	srv := New(cfg, store.NewMemory())
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	reg := map[string]any{
		"public_key":     base64.RawURLEncoding.EncodeToString(der),
		"key_algo":       "ES256",
		"carrier_mccmnc": "46000",
		"sim_slot":       0,
		"device": map[string]any{
			"manufacturer": "Test",
			"model":        "Phone",
			"api":          36,
		},
		"app_version": "0.1.0",
	}
	body, _ := json.Marshal(reg)
	resp, err := http.Post(ts.URL+"/api/v1/contributors", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("register status = %d", resp.StatusCode)
	}
	var registered struct {
		ID string `json:"contributor_id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&registered); err != nil {
		t.Fatal(err)
	}
	if registered.ID == "" {
		t.Fatal("empty contributor id")
	}

	now := time.Now().UTC()
	obs := map[string]any{
		"obs_id":      "c6c7e3dc-64b4-4f4c-a45b-8e5b7029e6f7",
		"captured_at": now.Format(time.RFC3339),
		"h3_r9":       "8928308280fffff",
		"accuracy_m":  8.5,
		"home_mccmnc": "46000",
		"carrier":     "CMCC",
		"rat":         "NR_NSA",
		"band":        "n78",
		"signal": map[string]any{
			"rsrp_dbm": -96,
			"rsrq_db":  -11,
			"sinr_db":  9,
			"level":    3,
		},
		"probes": []map[string]any{
			{"target": "local-01", "kind": "ping", "ms": 30.0, "ok": true},
			{"target": "local-01", "kind": "down", "bytes": 262144, "ms": 800.0, "mbps": 40.0, "ok": true},
			{"target": "local-01", "kind": "up", "bytes": 65536, "ms": 300.0, "mbps": 8.0, "ok": true},
			{"target": "local-01", "kind": "udp_loss", "loss_pct": 1.0, "ok": true},
		},
		"data_used_bytes": 348000,
		"flags": map[string]any{
			"vpn":        false,
			"moving":     true,
			"transition": false,
		},
	}
	upload := map[string]any{"schema_version": 1, "observations": []any{obs}}
	payload, _ := json.Marshal(upload)
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/observations", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-SM-Key", registered.ID)
	tsHeader := strconv.FormatInt(now.Unix(), 10)
	nonce := "abcdef1234567890"
	req.Header.Set("X-SM-Timestamp", tsHeader)
	req.Header.Set("X-SM-Nonce", nonce)
	digest := sha256.Sum256(auth.Canonical(req.Method, req.URL.RequestURI(), auth.BodyHash(payload), tsHeader, nonce))
	sig, err := ecdsa.SignASN1(rand.Reader, priv, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-SM-Signature", base64.RawURLEncoding.EncodeToString(sig))
	resp2, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		var errBody any
		_ = json.NewDecoder(resp2.Body).Decode(&errBody)
		t.Fatalf("upload status = %d: %v", resp2.StatusCode, errBody)
	}

	resp3, err := http.Get(ts.URL + "/api/v1/map/cells?carrier=CMCC&rat=NR_NSA")
	if err != nil {
		t.Fatal(err)
	}
	defer resp3.Body.Close()
	if resp3.StatusCode != http.StatusOK {
		t.Fatalf("map status = %d", resp3.StatusCode)
	}
	var fc struct {
		Type     string `json:"type"`
		Features []struct {
			Properties map[string]any `json:"properties"`
		} `json:"features"`
	}
	if err := json.NewDecoder(resp3.Body).Decode(&fc); err != nil {
		t.Fatal(err)
	}
	if fc.Type != "FeatureCollection" || len(fc.Features) != 1 {
		t.Fatalf("unexpected map: %+v", fc)
	}
	if fmt.Sprint(fc.Features[0].Properties["carrier"]) != "CMCC" {
		t.Fatalf("unexpected properties: %+v", fc.Features[0].Properties)
	}
	reqDelete, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/v1/contributor/self", nil)
	reqDelete.Header.Set("X-SM-Key", registered.ID)
	delTS := strconv.FormatInt(time.Now().Unix(), 10)
	delNonce := "delete1234567890"
	reqDelete.Header.Set("X-SM-Timestamp", delTS)
	reqDelete.Header.Set("X-SM-Nonce", delNonce)
	delDigest := sha256.Sum256(auth.Canonical(http.MethodDelete, reqDelete.URL.RequestURI(), auth.BodyHash(nil), delTS, delNonce))
	delSig, err := ecdsa.SignASN1(rand.Reader, priv, delDigest[:])
	if err != nil {
		t.Fatal(err)
	}
	reqDelete.Header.Set("X-SM-Signature", base64.RawURLEncoding.EncodeToString(delSig))
	delResp, err := http.DefaultClient.Do(reqDelete)
	if err != nil {
		t.Fatal(err)
	}
	defer delResp.Body.Close()
	if delResp.StatusCode != http.StatusOK {
		t.Fatalf("delete status = %d", delResp.StatusCode)
	}

	resp4, err := http.Get(ts.URL + "/api/v1/map/cells?carrier=CMCC&rat=NR_NSA")
	if err != nil {
		t.Fatal(err)
	}
	defer resp4.Body.Close()
	var after struct {
		Features []any `json:"features"`
	}
	if err := json.NewDecoder(resp4.Body).Decode(&after); err != nil {
		t.Fatal(err)
	}
	if len(after.Features) != 0 {
		t.Fatalf("map still has %d features after deletion", len(after.Features))
	}
}
