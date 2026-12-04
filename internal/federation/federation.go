package federation

import (
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/qi-1021/signal-map-server/internal/domain"
)

const Protocol = "signal-map/federation/1"

type Metadata struct {
	Protocol    string `json:"protocol"`
	InstanceID  string `json:"instance_id"`
	PublicKey   string `json:"public_key"`
	SnapshotURL string `json:"snapshot_url"`
}

type Snapshot struct {
	Protocol    string                 `json:"protocol"`
	InstanceID  string                 `json:"instance_id"`
	GeneratedAt time.Time              `json:"generated_at"`
	WindowDays  int                    `json:"window_days"`
	Cells       []domain.CellAggregate `json:"cells"`
}

func LoadOrCreateKey(path string) (ed25519.PrivateKey, error) {
	if data, err := os.ReadFile(path); err == nil {
		block, _ := pem.Decode(data)
		if block == nil {
			return nil, errors.New("instance key is not PEM")
		}
		key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return nil, err
		}
		priv, ok := key.(ed25519.PrivateKey)
		if !ok {
			return nil, errors.New("instance key is not Ed25519")
		}
		return priv, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	_, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		return nil, err
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0o600); err != nil {
		return nil, err
	}
	return priv, nil
}

func PublicKeyBase64(priv ed25519.PrivateKey) string {
	pub := priv.Public().(ed25519.PublicKey)
	return base64.RawURLEncoding.EncodeToString(pub)
}

func Sign(priv ed25519.PrivateKey, body []byte) string {
	return base64.RawURLEncoding.EncodeToString(ed25519.Sign(priv, body))
}

func Verify(pubKeyBase64, signatureBase64 string, body []byte) error {
	pub, err := base64.RawURLEncoding.DecodeString(pubKeyBase64)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return errors.New("invalid federation public key")
	}
	sig, err := base64.RawURLEncoding.DecodeString(signatureBase64)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return errors.New("invalid federation signature")
	}
	if !ed25519.Verify(ed25519.PublicKey(pub), body, sig) {
		return errors.New("federation signature verification failed")
	}
	return nil
}

func Pull(ctx context.Context, baseURL string) (*Snapshot, error) {
	baseURL = strings.TrimRight(baseURL, "/")
	client := &http.Client{Timeout: 30 * time.Second}
	metaReq, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/.well-known/signal-map.json", nil)
	if err != nil {
		return nil, err
	}
	metaResp, err := client.Do(metaReq)
	if err != nil {
		return nil, err
	}
	defer metaResp.Body.Close()
	if metaResp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("peer metadata: HTTP %d", metaResp.StatusCode)
	}
	var meta Metadata
	if err := json.NewDecoder(io.LimitReader(metaResp.Body, 1<<20)).Decode(&meta); err != nil {
		return nil, err
	}
	if meta.Protocol != Protocol || meta.InstanceID == "" || meta.PublicKey == "" || meta.SnapshotURL == "" {
		return nil, errors.New("invalid peer metadata")
	}
	snapReq, err := http.NewRequestWithContext(ctx, http.MethodGet, meta.SnapshotURL, nil)
	if err != nil {
		return nil, err
	}
	snapResp, err := client.Do(snapReq)
	if err != nil {
		return nil, err
	}
	defer snapResp.Body.Close()
	if snapResp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("peer snapshot: HTTP %d", snapResp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(snapResp.Body, 64<<20))
	if err != nil {
		return nil, err
	}
	if err := Verify(meta.PublicKey, snapResp.Header.Get("X-SM-Federation-Signature"), body); err != nil {
		return nil, err
	}
	var snap Snapshot
	if err := json.Unmarshal(body, &snap); err != nil {
		return nil, err
	}
	if snap.Protocol != Protocol || snap.InstanceID != meta.InstanceID {
		return nil, errors.New("peer snapshot identity mismatch")
	}
	return &snap, nil
}
