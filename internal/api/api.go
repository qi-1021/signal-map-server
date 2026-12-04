package api

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/qi-1021/signal-map-server/internal/auth"
	"github.com/qi-1021/signal-map-server/internal/config"
	"github.com/qi-1021/signal-map-server/internal/domain"
	"github.com/qi-1021/signal-map-server/internal/federation"
	"github.com/qi-1021/signal-map-server/internal/geo"
	"github.com/qi-1021/signal-map-server/internal/score"
	"github.com/qi-1021/signal-map-server/internal/store"
)

const maxBatch = 500

type Server struct {
	cfg    config.Config
	st     store.Store
	nonces *auth.NonceCache
	mux    *http.ServeMux
	now    func() time.Time
}

func New(cfg config.Config, st store.Store) *Server {
	s := &Server{
		cfg:    cfg,
		st:     st,
		nonces: auth.NewNonceCache(5 * time.Minute),
		mux:    http.NewServeMux(),
		now:    func() time.Time { return time.Now().UTC() },
	}
	s.routes()
	return s
}

func (s *Server) Handler() http.Handler {
	return s.recoverMiddleware(s.logMiddleware(s.mux))
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /healthz", s.handleHealth)
	s.mux.HandleFunc("GET /", s.handleRoot)
	s.mux.HandleFunc("GET /api/v1/config", s.handleConfig)
	s.mux.HandleFunc("POST /api/v1/contributors", s.handleRegisterContributor)
	s.mux.HandleFunc("POST /api/v1/observations", s.handleObservations)
	s.mux.HandleFunc("DELETE /api/v1/contributor/self", s.handleDeleteContributor)
	s.mux.HandleFunc("GET /api/v1/map/manifest", s.handleManifest)
	s.mux.HandleFunc("GET /api/v1/map/cells", s.handleCells)
	s.mux.HandleFunc("GET /api/v1/cells/{h3}", s.handleCellDetail)
	s.mux.HandleFunc("GET /.well-known/signal-map.json", s.handleWellKnown)
	s.mux.HandleFunc("GET /federation/v1/aggregates", s.handleFederationAggregates)
	s.mux.HandleFunc("GET /probe/v1/ping", s.handleProbePing)
	s.mux.HandleFunc("GET /probe/v1/down", s.handleProbeDown)
	s.mux.HandleFunc("POST /probe/v1/up", s.handleProbeUp)
}

func (s *Server) handleRoot(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"name":    "signal-map-server",
		"project": "信号地图 / Signal Map",
		"api":     "/api/v1/config",
		"docs":    "https://github.com/qi-1021/signal-map-server",
	})
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"instance":    s.cfg.InstanceID,
		"server_time": s.now(),
	})
}

type registerRequest struct {
	ContributorID string `json:"contributor_id"`
	PublicKey     string `json:"public_key"`
	KeyAlgo       string `json:"key_algo"`
	CarrierMCCMNC string `json:"carrier_mccmnc"`
	SimSlot       int    `json:"sim_slot"`
	Device        struct {
		Manufacturer string `json:"manufacturer"`
		Model        string `json:"model"`
		API          int    `json:"api"`
	} `json:"device"`
	AppVersion string `json:"app_version"`
}

func (s *Server) handleRegisterContributor(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Content-Type") != "" && !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		writeError(w, http.StatusUnsupportedMediaType, "content_type", "application/json required")
		return
	}
	var req registerRequest
	if err := decodeJSON(w, r, s.cfg.MaxBodyBytes, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_json", err.Error())
		return
	}
	if req.KeyAlgo == "" {
		req.KeyAlgo = "ES256"
	}
	if req.KeyAlgo != "ES256" {
		writeError(w, http.StatusBadRequest, "unsupported_key", "only ES256 is supported")
		return
	}
	der, err := decodeKey(req.PublicKey)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_public_key", err.Error())
		return
	}
	if _, err := auth.ParseECDSAPublicKey(der); err != nil {
		writeError(w, http.StatusBadRequest, "bad_public_key", err.Error())
		return
	}
	if len(req.CarrierMCCMNC) < 5 || len(req.CarrierMCCMNC) > 6 {
		writeError(w, http.StatusBadRequest, "bad_mccmnc", "carrier_mccmnc must be 5 or 6 digits")
		return
	}
	id := auth.Fingerprint(der)
	c := domain.Contributor{
		ID:                 id,
		PublicKey:          der,
		KeyAlgo:            req.KeyAlgo,
		CarrierMCCMNC:      req.CarrierMCCMNC,
		SimSlot:            req.SimSlot,
		DeviceManufacturer: req.Device.Manufacturer,
		DeviceModel:        req.Device.Model,
		AppVersion:         req.AppVersion,
	}
	if err := s.st.RegisterContributor(r.Context(), c); err != nil {
		writeError(w, http.StatusConflict, "register_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"contributor_id": id,
		"key_algo":       "ES256",
		"created_at":     s.now(),
	})
}

type uploadRequest struct {
	SchemaVersion int                  `json:"schema_version"`
	Observations  []domain.Observation `json:"observations"`
}

func (s *Server) handleObservations(w http.ResponseWriter, r *http.Request) {
	body, err := readLimited(w, r, s.cfg.MaxBodyBytes)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_body", err.Error())
		return
	}
	keyID, ok := s.authenticate(w, r, body)
	if !ok {
		return
	}
	var req uploadRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_json", err.Error())
		return
	}
	if req.SchemaVersion != 1 {
		writeError(w, http.StatusBadRequest, "unsupported_schema", "schema_version must be 1")
		return
	}
	if len(req.Observations) == 0 || len(req.Observations) > maxBatch {
		writeError(w, http.StatusBadRequest, "bad_batch", fmt.Sprintf("observations must be 1..%d", maxBatch))
		return
	}
	for i := range req.Observations {
		if err := s.validateObservation(&req.Observations[i]); err != nil {
			writeError(w, http.StatusBadRequest, "bad_observation", fmt.Sprintf("observation %d: %s", i, err))
			return
		}
	}
	res, err := s.st.Ingest(r.Context(), keyID, req.Observations)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "ingest_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"accepted":    res.Accepted,
		"superseded":  res.Superseded,
		"rejected":    res.Rejected,
		"map_version": s.now().Format(time.RFC3339),
	})
}

func (s *Server) authenticate(w http.ResponseWriter, r *http.Request, body []byte) (string, bool) {
	keyID := r.Header.Get("X-SM-Key")
	if keyID == "" {
		writeError(w, http.StatusUnauthorized, "missing_key", "X-SM-Key required")
		return "", false
	}
	contributor, err := s.st.Contributor(r.Context(), keyID)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusUnauthorized, "unknown_key", "contributor not registered")
		return "", false
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", err.Error())
		return "", false
	}
	pub, err := auth.ParseECDSAPublicKey(contributor.PublicKey)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "bad_stored_key", "stored public key cannot be parsed")
		return "", false
	}
	timestamp := r.Header.Get("X-SM-Timestamp")
	nonce := r.Header.Get("X-SM-Nonce")
	signature := r.Header.Get("X-SM-Signature")
	if timestamp == "" || nonce == "" || signature == "" {
		writeError(w, http.StatusUnauthorized, "missing_signature", "signed request headers required")
		return "", false
	}
	if err := auth.Verify(pub, r.Method, r.URL.RequestURI(), body, timestamp, nonce, signature); err != nil {
		writeError(w, http.StatusUnauthorized, "bad_signature", err.Error())
		return "", false
	}
	if !s.nonces.Accept(nonce) {
		writeError(w, http.StatusConflict, "replay", "nonce already used")
		return "", false
	}
	return keyID, true
}

func (s *Server) handleDeleteContributor(w http.ResponseWriter, r *http.Request) {
	body, err := readLimited(w, r, s.cfg.MaxBodyBytes)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_body", err.Error())
		return
	}
	keyID, ok := s.authenticate(w, r, body)
	if !ok {
		return
	}
	if err := s.st.DeleteContributor(r.Context(), keyID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "contributor not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "delete_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "contributor_id": keyID})
}

func (s *Server) validateObservation(obs *domain.Observation) error {
	if _, err := uuid.Parse(obs.ObsID); err != nil {
		return errors.New("obs_id must be a UUID")
	}
	if obs.CapturedAt.IsZero() {
		return errors.New("captured_at required")
	}
	if obs.CapturedAt.After(s.now().Add(10 * time.Minute)) {
		return errors.New("captured_at is too far in the future")
	}
	if _, err := geo.ValidateCell9(obs.H3R9); err != nil {
		return err
	}
	if rid := normalizeCarrier(obs.HomeMCCMNC, obs.Carrier); rid != "" {
		obs.Carrier = rid
	}
	if obs.Carrier == "" {
		return errors.New("carrier required")
	}
	switch obs.RAT {
	case domain.RATLTE, domain.RATNRNSA, domain.RATNRSA, domain.RATUnknown:
	default:
		return errors.New("invalid rat")
	}
	if len(obs.Probes) > 64 {
		return errors.New("too many probes")
	}
	for _, p := range obs.Probes {
		if p.Target == "" || p.Kind == "" {
			return errors.New("probe target and kind required")
		}
		if p.Bytes < 0 {
			return errors.New("probe bytes must be >= 0")
		}
	}
	obs.ScoreVersion = score.Version
	obs.Score, _ = score.Compute(*obs)
	return nil
}

func (s *Server) handleConfig(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"instance": map[string]any{
			"id":       s.cfg.InstanceID,
			"base_url": s.cfg.PublicBaseURL,
		},
		"score_version": score.Version,
		"limits": map[string]any{
			"max_batch":        maxBatch,
			"max_body_bytes":   s.cfg.MaxBodyBytes,
			"map_window_days":  s.cfg.MapWindowDays,
			"min_contributors": s.cfg.MinContributors,
		},
		"modes": []map[string]any{
			{"id": "quick", "name": "快速测量", "estimated_mb": 2, "cap_mb": 5, "targets": 3},
			{"id": "standard", "name": "标准测量", "estimated_mb": 8, "cap_mb": 20, "targets": 8},
			{"id": "deep", "name": "深度测量", "estimated_mb": 30, "cap_mb": 60, "targets": 12},
			{"id": "continuous_low", "name": "持续省流", "estimated_mb_per_hour": 32, "cap_mb": 100},
			{"id": "continuous_standard", "name": "持续标准", "estimated_mb_per_hour": 100, "cap_mb": 300},
		},
		"probes": []map[string]any{
			{
				"id":        "local-01",
				"name":      "本地探针",
				"region":    "local",
				"base_url":  s.cfg.PublicBaseURL + "/probe",
				"carriers":  []string{"CMCC", "CU", "CT", "CBN"},
				"max_bytes": 1 << 20,
				"udp_echo":  false,
				"enabled":   true,
			},
		},
		"capabilities": map[string]any{
			"federation": len(s.cfg.InstancePrivateKey) > 0,
			"udp_loss":   false,
			"tiles":      false,
			"geojson":    true,
		},
	})
}

func (s *Server) handleManifest(w http.ResponseWriter, _ *http.Request) {
	layers := make([]map[string]string, 0, 20)
	for _, carrier := range []string{domain.CarrierCMCC, domain.CarrierCU, domain.CarrierCT, domain.CarrierCBN, domain.CarrierAll} {
		for _, rat := range []domain.RAT{domain.RATLTE, domain.RATNRNSA, domain.RATNRSA, domain.RATNRAll} {
			for _, metric := range []string{"score", "availability", "down", "up", "latency", "loss", "rsrp"} {
				layers = append(layers, map[string]string{
					"carrier": carrier,
					"rat":     string(rat),
					"metric":  metric,
				})
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"snapshot_id":      s.now().Format("20060102T150405Z"),
		"score_version":    score.Version,
		"window_days":      s.cfg.MapWindowDays,
		"min_contributors": s.cfg.MinContributors,
		"geojson_url":      "/api/v1/map/cells",
		"layers":           layers,
	})
}

func (s *Server) handleCells(w http.ResponseWriter, r *http.Request) {
	filter, err := parseFilter(r, s.cfg)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_filter", err.Error())
		return
	}
	aggregates, err := s.st.Aggregates(r.Context(), filter)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "query_failed", err.Error())
		return
	}
	features := make([]feature, 0, len(aggregates))
	for _, a := range aggregates {
		features = append(features, toFeature(a))
	}
	writeJSON(w, http.StatusOK, featureCollection{
		Type:     "FeatureCollection",
		Features: features,
	})
}

func (s *Server) handleCellDetail(w http.ResponseWriter, r *http.Request) {
	filter, err := parseFilter(r, s.cfg)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_filter", err.Error())
		return
	}
	h3 := r.PathValue("h3")
	if _, err := geo.ValidateCell9(h3); err != nil {
		writeError(w, http.StatusBadRequest, "bad_h3", err.Error())
		return
	}
	a, err := s.st.CellDetail(r.Context(), h3, filter)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no data for this cell and filter")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "query_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, a)
}

func (s *Server) handleWellKnown(w http.ResponseWriter, r *http.Request) {
	enabled := len(s.cfg.InstancePrivateKey) > 0
	meta := map[string]any{
		"protocol":    federation.Protocol,
		"instance_id": s.cfg.InstanceID,
		"base_url":    s.cfg.PublicBaseURL,
		"public_key":  nil,
		"capabilities": map[string]bool{
			"aggregate_snapshot": enabled,
			"token_snapshot":     false,
		},
	}
	if enabled {
		base := strings.TrimRight(s.cfg.PublicBaseURL, "/")
		if base == "" {
			scheme := "http"
			if r.TLS != nil {
				scheme = "https"
			}
			base = scheme + "://" + r.Host
		}
		meta["public_key"] = federation.PublicKeyBase64(s.cfg.InstancePrivateKey)
		meta["snapshot_url"] = base + "/federation/v1/aggregates"
	}
	writeJSON(w, http.StatusOK, meta)
}

func (s *Server) handleFederationAggregates(w http.ResponseWriter, r *http.Request) {
	if len(s.cfg.InstancePrivateKey) == 0 {
		writeError(w, http.StatusServiceUnavailable, "federation_disabled", "instance key is not configured")
		return
	}
	window := s.cfg.MapWindowDays
	if v := r.URL.Query().Get("window"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 3650 {
			writeError(w, http.StatusBadRequest, "bad_window", "window must be 1..3650 days")
			return
		}
		window = n
	}
	cells := make([]domain.CellAggregate, 0)
	for _, carrier := range []string{domain.CarrierCMCC, domain.CarrierCU, domain.CarrierCT, domain.CarrierCBN} {
		for _, rat := range []domain.RAT{domain.RATLTE, domain.RATNRNSA, domain.RATNRSA} {
			part, err := s.st.LocalAggregates(r.Context(), domain.MapFilter{
				Carrier: carrier, RAT: rat, WindowDays: window, MinN: 1,
			})
			if err != nil {
				writeError(w, http.StatusInternalServerError, "federation_build_failed", err.Error())
				return
			}
			cells = append(cells, part...)
		}
	}
	snap := federation.Snapshot{
		Protocol:    federation.Protocol,
		InstanceID:  s.cfg.InstanceID,
		GeneratedAt: s.now(),
		WindowDays:  window,
		Cells:       cells,
	}
	body, err := json.Marshal(snap)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "federation_encode_failed", err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-SM-Federation-Signature", federation.Sign(s.cfg.InstancePrivateKey, body))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

func (s *Server) handleProbePing(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"nonce":     r.URL.Query().Get("nonce"),
		"node":      s.cfg.InstanceID,
		"server_ms": s.now().UnixMilli(),
	})
}

func (s *Server) handleProbeDown(w http.ResponseWriter, r *http.Request) {
	n, err := strconv.ParseInt(r.URL.Query().Get("bytes"), 10, 64)
	if err != nil || n <= 0 {
		writeError(w, http.StatusBadRequest, "bad_bytes", "bytes must be a positive integer")
		return
	}
	if n > 4<<20 {
		writeError(w, http.StatusBadRequest, "too_large", "max download probe is 4 MiB")
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "no-store, no-transform")
	w.Header().Set("Content-Length", strconv.FormatInt(n, 10))
	buf := make([]byte, 32*1024)
	var written int64
	for written < n {
		chunk := int64(len(buf))
		if n-written < chunk {
			chunk = n - written
		}
		if _, err := rand.Read(buf[:chunk]); err != nil {
			return
		}
		m, err := w.Write(buf[:chunk])
		written += int64(m)
		if err != nil {
			return
		}
	}
}

func (s *Server) handleProbeUp(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	n, err := io.Copy(io.Discard, io.LimitReader(r.Body, 4<<20+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_upload", err.Error())
		return
	}
	if n > 4<<20 {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", "max upload probe is 4 MiB")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"received": n, "server_ms": s.now().UnixMilli()})
}

func parseFilter(r *http.Request, cfg config.Config) (domain.MapFilter, error) {
	q := r.URL.Query()
	f := domain.MapFilter{
		Carrier:    strings.ToUpper(q.Get("carrier")),
		RAT:        domain.RAT(strings.ToUpper(q.Get("rat"))),
		WindowDays: cfg.MapWindowDays,
		MinN:       cfg.MinContributors,
	}
	if f.Carrier == "" {
		f.Carrier = domain.CarrierAll
	}
	if f.RAT == "" {
		f.RAT = domain.RATAll
	}
	switch f.Carrier {
	case domain.CarrierCMCC, domain.CarrierCU, domain.CarrierCT, domain.CarrierCBN, domain.CarrierAll:
	default:
		return f, fmt.Errorf("unsupported carrier %q", f.Carrier)
	}
	switch f.RAT {
	case domain.RATLTE, domain.RATNRNSA, domain.RATNRSA, domain.RATNRAll, domain.RATAll:
	default:
		return f, fmt.Errorf("unsupported rat %q", f.RAT)
	}
	if v := q.Get("window"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 3650 {
			return f, errors.New("window must be 1..3650 days")
		}
		f.WindowDays = n
	}
	if v := q.Get("min_n"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 10000 {
			return f, errors.New("min_n must be 1..10000")
		}
		f.MinN = n
	}
	return f, nil
}

type featureCollection struct {
	Type     string    `json:"type"`
	Features []feature `json:"features"`
}

type feature struct {
	Type       string         `json:"type"`
	ID         string         `json:"id"`
	Geometry   geometry       `json:"geometry"`
	Properties map[string]any `json:"properties"`
}

type geometry struct {
	Type        string    `json:"type"`
	Coordinates []float64 `json:"coordinates"`
}

func toFeature(a domain.CellAggregate) feature {
	return feature{
		Type: "Feature",
		ID:   a.H3R9,
		Geometry: geometry{
			Type:        "Point",
			Coordinates: []float64{a.Longitude, a.Latitude},
		},
		Properties: map[string]any{
			"h3":               a.H3R9,
			"carrier":          a.Carrier,
			"rat":              a.RAT,
			"n":                a.N,
			"contributor_n":    a.ContributorN,
			"score":            round1(a.Score),
			"score_p10":        round1(a.ScoreP10),
			"score_p90":        round1(a.ScoreP90),
			"down_mbps":        roundPtr(a.DownMbps),
			"up_mbps":          roundPtr(a.UpMbps),
			"latency_ms":       roundPtr(a.LatencyMS),
			"jitter_ms":        roundPtr(a.JitterMS),
			"loss_pct":         roundPtr(a.LossPct),
			"rsrp_dbm":         a.RSRPDBm,
			"confidence":       round3(a.Confidence),
			"last_captured_at": a.LastCapturedAt,
		},
	}
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }
func round3(v float64) float64 { return math.Round(v*1000) / 1000 }
func roundPtr(v *float64) any {
	if v == nil {
		return nil
	}
	return round1(*v)
}

func normalizeCarrier(mccmnc, requested string) string {
	switch mccmnc {
	case "46000", "46002", "46004", "46007", "46008":
		return domain.CarrierCMCC
	case "46001", "46006", "46009":
		return domain.CarrierCU
	case "46003", "46005", "46011":
		return domain.CarrierCT
	case "46015":
		return domain.CarrierCBN
	}
	switch requested {
	case domain.CarrierCMCC, domain.CarrierCU, domain.CarrierCT, domain.CarrierCBN:
		return requested
	}
	return ""
}

func decodeKey(s string) ([]byte, error) {
	for _, enc := range []*base64.Encoding{
		base64.RawURLEncoding, base64.URLEncoding, base64.RawStdEncoding, base64.StdEncoding,
	} {
		if b, err := enc.DecodeString(s); err == nil && len(b) > 0 {
			return b, nil
		}
	}
	return nil, errors.New("public key must be base64url DER")
}

func decodeJSON(w http.ResponseWriter, r *http.Request, max int64, dst any) error {
	body, err := readLimited(w, r, max)
	if err != nil {
		return err
	}
	dec := json.NewDecoder(strings.NewReader(string(body)))
	dec.DisallowUnknownFields()
	return dec.Decode(dst)
}

func readLimited(w http.ResponseWriter, r *http.Request, max int64) ([]byte, error) {
	r.Body = http.MaxBytesReader(w, r.Body, max)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}
	return body, nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{
		"error": map[string]string{"code": code, "message": message},
	})
}

func (s *Server) recoverMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				log.Printf("panic: %v", v)
				writeError(w, http.StatusInternalServerError, "internal", "internal server error")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func (s *Server) logMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r)
		log.Printf("%s %s %s", r.Method, r.URL.RequestURI(), time.Since(start).Round(time.Millisecond))
	})
}

func RequestID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return fmt.Sprintf("%x", b)
}

func HashBody(body []byte) string {
	h := sha256.Sum256(body)
	return fmt.Sprintf("%x", h[:])
}
