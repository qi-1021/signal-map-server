package auth

import (
	"crypto/ecdsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base32"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

const MaxClockSkew = 5 * time.Minute

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

func ParseECDSAPublicKey(der []byte) (*ecdsa.PublicKey, error) {
	key, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return nil, fmt.Errorf("parse public key: %w", err)
	}
	pub, ok := key.(*ecdsa.PublicKey)
	if !ok {
		return nil, errors.New("public key is not ECDSA")
	}
	return pub, nil
}

func Fingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	return "sm_" + strings.ToLower(b32.EncodeToString(sum[:16]))
}

func BodyHash(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

func Canonical(method, path, bodyHash, timestamp, nonce string) []byte {
	return []byte(strings.Join([]string{
		strings.ToUpper(method),
		path,
		bodyHash,
		timestamp,
		nonce,
	}, "\n"))
}

func Verify(pub *ecdsa.PublicKey, method, path string, body []byte, timestamp, nonce, signature string) error {
	ts, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return errors.New("invalid timestamp")
	}
	now := time.Now()
	reqTime := time.Unix(ts, 0)
	if now.Sub(reqTime) > MaxClockSkew || reqTime.Sub(now) > MaxClockSkew {
		return errors.New("timestamp outside allowed skew")
	}
	if len(nonce) < 12 || len(nonce) > 128 {
		return errors.New("invalid nonce")
	}
	sig, err := base64.RawURLEncoding.DecodeString(signature)
	if err != nil {
		return errors.New("invalid signature encoding")
	}
	digest := sha256.Sum256(Canonical(method, path, BodyHash(body), timestamp, nonce))
	if !ecdsa.VerifyASN1(pub, digest[:], sig) {
		return errors.New("signature verification failed")
	}
	return nil
}

type NonceCache struct {
	mu     sync.Mutex
	seen   map[string]time.Time
	ttl    time.Duration
	lastGC time.Time
}

func NewNonceCache(ttl time.Duration) *NonceCache {
	return &NonceCache{seen: make(map[string]time.Time), ttl: ttl, lastGC: time.Now()}
}

func (c *NonceCache) Accept(nonce string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	if now.Sub(c.lastGC) > c.ttl {
		for k, exp := range c.seen {
			if now.After(exp) {
				delete(c.seen, k)
			}
		}
		c.lastGC = now
	}
	if exp, ok := c.seen[nonce]; ok && now.Before(exp) {
		return false
	}
	c.seen[nonce] = now.Add(c.ttl)
	return true
}
