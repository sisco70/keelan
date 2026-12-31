// Package api implements the KeeLan HTTP v1 REST API, bearer-token authentication,
// and single-use short-PIN device pairing.
package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	qrcode "github.com/skip2/go-qrcode"

	"keelan/server/internal/store"
	"keelan/server/internal/users"
)

type ctxKey string

const (
	ctxUserKey          ctxKey = "kp_user"
	maxRegistrationsIP         = 3
	registerRateWindow         = time.Hour
)

// PairConfig holds server metadata needed for certificate fetch, PIN exchange,
// open LAN registration, and optional /admin Web UI.
type PairConfig struct {
	Version        string
	ConfigDir      string
	CertDER        []byte
	Fingerprint    string
	FingerprintB64 string
	AdvertiseHost  string
	Subnet         string
	PinManager     *PinManager
	AdminPassword  string
	AllowRegister  bool
	MaxUsers       int
}

// Server wraps the multi-user authenticated HTTP handler for the KeeLan v1 API.
type Server struct {
	stores    *store.MultiStore
	users     *users.Manager
	maxBodyMB int64
	pair      *PairConfig
	adminWeb  *adminWeb
	mux       *http.ServeMux

	regMu         sync.Mutex
	allowRegister bool
	regHits       map[string][]time.Time // client IP -> timestamps within registerRateWindow
}

// NewServer constructs a multi-user isolated HTTP handler for KeeLan.
func NewServer(ms *store.MultiStore, um *users.Manager, maxBodyMB int64, pair ...*PairConfig) *Server {
	if maxBodyMB <= 0 {
		maxBodyMB = 100
	}
	var pc *PairConfig
	if len(pair) > 0 {
		pc = pair[0]
	}
	allowReg := false
	var adm *adminWeb
	if pc != nil {
		allowReg = loadSettingsAllowRegister(pc.ConfigDir, pc.AllowRegister)
		if strings.TrimSpace(pc.AdminPassword) != "" {
			adm = newAdminWeb(pc.AdminPassword)
		}
	}
	s := &Server{
		stores:        ms,
		users:         um,
		maxBodyMB:     maxBodyMB,
		pair:          pc,
		adminWeb:      adm,
		mux:           http.NewServeMux(),
		allowRegister: allowReg,
		regHits:       make(map[string][]time.Time),
	}
	s.routes()
	return s
}

// ServeHTTP implements http.Handler by delegating to the internal ServeMux.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

// routes registers all unauthenticated bootstrap/health endpoints, authenticated vault endpoints,
// and (when KP_ADMIN_PASSWORD is set) the opt-in /admin Web UI.
func (s *Server) routes() {
	s.mux.HandleFunc("GET /v1/health", s.handleHealth)
	s.mux.HandleFunc("GET /v1/cert", s.handleGetCert)
	s.mux.HandleFunc("POST /v1/pair/exchange", s.handlePairExchange)
	s.mux.HandleFunc("POST /v1/register", s.handleRegister)
	s.mux.HandleFunc("GET /v1/me", s.withAuth(s.handleMe))
	s.mux.HandleFunc("POST /v1/me/pair", s.withAuth(s.handleMePair))
	s.mux.HandleFunc("GET /v1/vaults", s.withAuth(s.handleListVaults))
	s.mux.HandleFunc("GET /v1/vaults/{id}/meta", s.withAuth(s.handleGetMeta))
	s.mux.HandleFunc("GET /v1/vaults/{id}", s.withAuth(s.handleGetVault))
	s.mux.HandleFunc("PUT /v1/vaults/{id}", s.withAuth(s.handlePutVault))
	s.mux.HandleFunc("GET /v1/vaults/{id}/conflicts", s.withAuth(s.handleListConflicts))
	s.mux.HandleFunc("POST /v1/vaults/{id}/conflicts", s.withAuth(s.handlePostConflict))
	s.mux.HandleFunc("GET /v1/vaults/{id}/conflicts/{name}", s.withAuth(s.handleGetConflict))
	s.mux.HandleFunc("DELETE /v1/vaults/{id}/conflicts/{name}", s.withAuth(s.handleDeleteConflict))
	if s.adminWeb != nil {
		s.registerAdminWebRoutes()
	}
}

// withAuth enforces Bearer token authentication and attaches the resolved username to the request context.
func (s *Server) withAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if !strings.HasPrefix(auth, "Bearer ") {
			writeJSONError(w, http.StatusUnauthorized, "missing bearer token")
			return
		}
		got := strings.TrimPrefix(auth, "Bearer ")
		user, ok := s.users.Authenticate(got)
		if !ok {
			writeJSONError(w, http.StatusUnauthorized, "invalid bearer token")
			return
		}
		ctx := context.WithValue(r.Context(), ctxUserKey, user)
		next(w, r.WithContext(ctx))
	}
}

// storeFor resolves the authenticated user's isolated vault Store from the request context.
func (s *Server) storeFor(r *http.Request) (*store.Store, error) {
	user, _ := r.Context().Value(ctxUserKey).(string)
	if user == "" {
		return nil, errors.New("unauthenticated")
	}
	return s.stores.ForUser(user)
}

// handleHealth returns a lightweight unauthenticated liveness response for clients and Docker healthchecks.
func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"version":        "1",
		"allow_register": s.isRegisterAllowed(),
	})
}

// handleGetCert serves the server's leaf X.509 certificate in DER format for TOFU/pinned pairing.
func (s *Server) handleGetCert(w http.ResponseWriter, _ *http.Request) {
	if s.pair == nil || len(s.pair.CertDER) == 0 {
		writeJSONError(w, http.StatusNotFound, "certificate endpoint not configured")
		return
	}
	w.Header().Set("Content-Type", "application/pkix-cert")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(s.pair.CertDER)
}

// handlePairExchange validates a single-use 8-character PIN and returns the user's bearer token and TLS pin metadata.
func (s *Server) handlePairExchange(w http.ResponseWriter, r *http.Request) {
	if s.pair == nil || s.pair.PinManager == nil {
		writeJSONError(w, http.StatusNotFound, "PIN pairing not enabled")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var req struct {
		PIN string `json:"pin"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid json body")
		return
	}
	username, err := s.pair.PinManager.Consume(req.PIN)
	if err != nil {
		writeJSONError(w, http.StatusUnauthorized, err.Error())
		return
	}
	tok, err := s.users.GetToken(username)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "user token unavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"user":         username,
		"token":        tok,
		"subnet":       s.pair.Subnet,
		"fingerprint":  s.pair.Fingerprint,
		"cert_der_b64": base64.StdEncoding.EncodeToString(s.pair.CertDER),
	})
}

func (s *Server) handleListVaults(w http.ResponseWriter, r *http.Request) {
	st, err := s.storeFor(r)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	vaults, err := st.ListVaults()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"vaults": vaults})
}

func (s *Server) handleGetMeta(w http.ResponseWriter, r *http.Request) {
	st, err := s.storeFor(r)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	id := r.PathValue("id")
	meta, err := st.GetMeta(id)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	w.Header().Set("ETag", fmt.Sprintf(`"%s"`, meta.SHA256))
	writeJSON(w, http.StatusOK, meta)
}

func (s *Server) handleGetVault(w http.ResponseWriter, r *http.Request) {
	st, err := s.storeFor(r)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	id := r.PathValue("id")
	data, meta, err := st.GetVault(id)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}

	etag := fmt.Sprintf(`"%s"`, meta.SHA256)
	w.Header().Set("ETag", etag)
	w.Header().Set("X-Vault-SHA256", meta.SHA256)

	if inm := strings.Trim(strings.TrimSpace(r.Header.Get("If-None-Match")), `"`); inm != "" && strings.EqualFold(inm, meta.SHA256) {
		w.WriteHeader(http.StatusNotModified)
		return
	}

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(data)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) handlePutVault(w http.ResponseWriter, r *http.Request) {
	st, err := s.storeFor(r)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	id := r.PathValue("id")
	r.Body = http.MaxBytesReader(w, r.Body, s.maxBodyMB<<20)
	data, err := io.ReadAll(r.Body)
	if err != nil {
		writeJSONError(w, http.StatusRequestEntityTooLarge, "request body too large or unreadable")
		return
	}

	ifMatch := r.Header.Get("If-Match")
	deviceName := r.Header.Get("X-Device-Name")

	meta, err := st.PutVault(id, data, ifMatch, deviceName)
	if err != nil {
		var ce *store.ConflictError
		if errors.As(err, &ce) {
			w.Header().Set("ETag", fmt.Sprintf(`"%s"`, ce.Current.SHA256))
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":   "conflict",
				"current": ce.Current,
			})
			return
		}
		s.writeStoreError(w, err)
		return
	}

	w.Header().Set("ETag", fmt.Sprintf(`"%s"`, meta.SHA256))
	writeJSON(w, http.StatusOK, meta)
}

func (s *Server) handleListConflicts(w http.ResponseWriter, r *http.Request) {
	st, err := s.storeFor(r)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	id := r.PathValue("id")
	list, err := st.ListConflicts(id)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"conflicts": list})
}

func (s *Server) handlePostConflict(w http.ResponseWriter, r *http.Request) {
	st, err := s.storeFor(r)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	id := r.PathValue("id")
	r.Body = http.MaxBytesReader(w, r.Body, s.maxBodyMB<<20)
	data, err := io.ReadAll(r.Body)
	if err != nil {
		writeJSONError(w, http.StatusRequestEntityTooLarge, "request body too large or unreadable")
		return
	}

	info, err := st.AddConflict(id, data, r.Header.Get("X-Device-Name"))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, info)
}

func (s *Server) handleGetConflict(w http.ResponseWriter, r *http.Request) {
	st, err := s.storeFor(r)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	id := r.PathValue("id")
	name := r.PathValue("name")
	data, err := st.GetConflict(id, name)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(data)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) handleDeleteConflict(w http.ResponseWriter, r *http.Request) {
	st, err := s.storeFor(r)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	id := r.PathValue("id")
	name := r.PathValue("name")
	if err := st.DeleteConflict(id, name); err != nil {
		s.writeStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) isRegisterAllowed() bool {
	s.regMu.Lock()
	defer s.regMu.Unlock()
	return s.allowRegister
}

func (s *Server) setRegisterAllowed(allow bool) error {
	var cfgDir string
	if s.pair != nil {
		cfgDir = s.pair.ConfigDir
	}
	if err := saveSettingsAllowRegister(cfgDir, allow); err != nil {
		return err
	}
	s.regMu.Lock()
	s.allowRegister = allow
	s.regMu.Unlock()
	return nil
}

func (s *Server) allowRegisterRate(ip string) bool {
	s.regMu.Lock()
	defer s.regMu.Unlock()
	now := time.Now()
	cutoff := now.Add(-registerRateWindow)
	var kept []time.Time
	for _, ts := range s.regHits[ip] {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	if len(kept) >= maxRegistrationsIP {
		s.regHits[ip] = kept
		return false
	}
	s.regHits[ip] = append(kept, now)
	return true
}

// handleRegister allows self-registration for NEW usernames only when Open LAN Registration is enabled.
// Existing usernames always return 409 Conflict (case-insensitive) so existing accounts remain protected.
func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	if s.pair == nil || !s.isRegisterAllowed() {
		writeJSONError(w, http.StatusForbidden, "new user registration is disabled on this server")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var req struct {
		User string `json:"user"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid json body")
		return
	}
	username := strings.TrimSpace(req.User)
	if err := users.ValidateUsername(username); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !s.allowRegisterRate(clientIP(r)) {
		writeJSONError(w, http.StatusTooManyRequests, "registration rate limit exceeded; try again later")
		return
	}
	tok, err := s.users.AddUserWithLimit(username, s.pair.MaxUsers)
	if err != nil {
		s.writeUserError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"user":         username,
		"token":        tok,
		"subnet":       s.pair.Subnet,
		"fingerprint":  s.pair.Fingerprint,
		"cert_der_b64": base64.StdEncoding.EncodeToString(s.pair.CertDER),
	})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	user, _ := r.Context().Value(ctxUserKey).(string)
	writeJSON(w, http.StatusOK, map[string]any{
		"user": user,
	})
}

func (s *Server) handleMePair(w http.ResponseWriter, r *http.Request) {
	user, _ := r.Context().Value(ctxUserKey).(string)
	tok, err := s.users.GetToken(user)
	if err != nil {
		s.writeUserError(w, err)
		return
	}
	payload, err := s.buildPairPayload(user, tok)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, payload)
}

func (s *Server) buildPairPayload(username, token string) (map[string]any, error) {
	out := map[string]any{
		"user": username,
	}
	if s.pair == nil {
		return out, nil
	}
	if s.pair.PinManager != nil {
		pin, exp, err := s.pair.PinManager.GenerateForUser(username, 5*time.Minute)
		if err != nil {
			return nil, fmt.Errorf("generate pin: %w", err)
		}
		out["pin"] = pin
		out["expires_at"] = exp.UTC().Format(time.RFC3339)
	}
	fpUp := strings.ToUpper(s.pair.Fingerprint)
	if len(fpUp) >= 8 {
		out["verify_code"] = fpUp[:4] + "-" + fpUp[4:8]
	}
	if s.pair.AdvertiseHost != "" {
		out["host"] = s.pair.AdvertiseHost
	}
	if s.pair.AdvertiseHost != "" && s.pair.FingerprintB64 != "" {
		q := url.Values{}
		q.Set("h", s.pair.AdvertiseHost)
		q.Set("f", s.pair.FingerprintB64)
		q.Set("t", token)
		if s.pair.Subnet != "" {
			q.Set("s", s.pair.Subnet)
		}
		pairURI := "keelan://pair?" + q.Encode()
		out["pair_uri"] = pairURI
		if png, err := qrcode.Encode(pairURI, qrcode.Low, 256); err == nil {
			out["qr_png_b64"] = base64.StdEncoding.EncodeToString(png)
		}
	}
	return out, nil
}

func (s *Server) writeUserError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, users.ErrInvalidUser):
		writeJSONError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, users.ErrUserExists):
		writeJSONError(w, http.StatusConflict, "user already exists — use Pair device from an existing device")
	case errors.Is(err, users.ErrUserNotFound):
		writeJSONError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, users.ErrMaxUsers):
		writeJSONError(w, http.StatusForbidden, err.Error())
	default:
		writeJSONError(w, http.StatusInternalServerError, err.Error())
	}
}

func (s *Server) writeStoreError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeJSONError(w, http.StatusNotFound, "not found")
	case errors.Is(err, store.ErrInvalidID):
		writeJSONError(w, http.StatusBadRequest, "invalid identifier")
	case errors.Is(err, store.ErrInvalidKDBX):
		writeJSONError(w, http.StatusBadRequest, "invalid kdbx file header")
	default:
		writeJSONError(w, http.StatusInternalServerError, err.Error())
	}
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
