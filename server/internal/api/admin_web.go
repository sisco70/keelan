package api

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

//go:embed admin.html
var adminHTML []byte

const (
	adminCookieName     = "keelan_admin_session"
	adminSessionIdleTTL = 15 * time.Minute
	adminMaxLoginFails  = 5
	adminLockoutTTL     = 5 * time.Minute
)

type loginAttempt struct {
	Fails       int
	LockedUntil time.Time
}

type adminWeb struct {
	passHash [32]byte

	mu       sync.Mutex
	sessions map[string]time.Time // token -> expiresAt
	attempts map[string]loginAttempt
}

func newAdminWeb(password string) *adminWeb {
	return &adminWeb{
		passHash: sha256.Sum256([]byte(password)),
		sessions: make(map[string]time.Time),
		attempts: make(map[string]loginAttempt),
	}
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (a *adminWeb) checkRateLimit(ip string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	att, ok := a.attempts[ip]
	if !ok {
		return true
	}
	if !att.LockedUntil.IsZero() && time.Now().Before(att.LockedUntil) {
		return false
	}
	if !att.LockedUntil.IsZero() && time.Now().After(att.LockedUntil) {
		delete(a.attempts, ip)
	}
	return true
}

func (a *adminWeb) recordLoginFailure(ip string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	att := a.attempts[ip]
	att.Fails++
	if att.Fails >= adminMaxLoginFails {
		att.LockedUntil = time.Now().Add(adminLockoutTTL)
		att.Fails = 0
	}
	a.attempts[ip] = att
}

func (a *adminWeb) clearLoginFailures(ip string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.attempts, ip)
}

func (a *adminWeb) createSession() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	tok := base64.RawURLEncoding.EncodeToString(buf)
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	for k, exp := range a.sessions {
		if now.After(exp) {
			delete(a.sessions, k)
		}
	}
	a.sessions[tok] = now.Add(adminSessionIdleTTL)
	return tok, nil
}

func (a *adminWeb) validateSession(tok string) bool {
	if tok == "" {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	exp, ok := a.sessions[tok]
	if !ok || time.Now().After(exp) {
		delete(a.sessions, tok)
		return false
	}
	a.sessions[tok] = time.Now().Add(adminSessionIdleTTL)
	return true
}

func (a *adminWeb) deleteSession(tok string) {
	if tok == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.sessions, tok)
}

func (a *adminWeb) verifyPassword(candidate string) bool {
	got := sha256.Sum256([]byte(candidate))
	return subtle.ConstantTimeCompare(a.passHash[:], got[:]) == 1
}

// registerAdminWebRoutes mounts /admin and /admin/api/* only when KP_ADMIN_PASSWORD is set.
func (s *Server) registerAdminWebRoutes() {
	s.mux.HandleFunc("GET /admin", s.handleAdminPage)
	s.mux.HandleFunc("GET /admin/", s.handleAdminPage)
	s.mux.HandleFunc("POST /admin/api/login", s.handleAdminLogin)
	s.mux.HandleFunc("POST /admin/api/logout", s.handleAdminLogout)
	s.mux.HandleFunc("GET /admin/api/status", s.withAdminSession(s.handleAdminStatus))
	s.mux.HandleFunc("POST /admin/api/settings", s.withAdminSession(s.handleAdminSettings))
	s.mux.HandleFunc("POST /admin/api/users", s.withAdminSession(s.handleAdminWebCreateUser))
	s.mux.HandleFunc("DELETE /admin/api/users/{name}", s.withAdminSession(s.handleAdminWebDeleteUser))
	s.mux.HandleFunc("POST /admin/api/users/{name}/pair", s.withAdminSession(s.handleAdminWebPairUser))
	s.mux.HandleFunc("POST /admin/api/users/{name}/rotate-token", s.withAdminSession(s.handleAdminWebRotateToken))
}

func (s *Server) handleAdminPage(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; script-src 'self' 'unsafe-inline'; frame-ancestors 'none'")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(adminHTML)
}

func checkAdminCSRF(r *http.Request) bool {
	if r.Header.Get("X-Requested-With") != "keelan-admin" {
		return false
	}
	if sfs := r.Header.Get("Sec-Fetch-Site"); sfs != "" && sfs != "same-origin" && sfs != "none" {
		return false
	}
	return true
}

func (s *Server) withAdminSession(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !checkAdminCSRF(r) {
			writeJSONError(w, http.StatusForbidden, "missing required admin header")
			return
		}
		c, err := r.Cookie(adminCookieName)
		if err != nil || !s.adminWeb.validateSession(c.Value) {
			writeJSONError(w, http.StatusUnauthorized, "admin login required")
			return
		}
		next(w, r)
	}
}

func (s *Server) handleAdminLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !checkAdminCSRF(r) {
		writeJSONError(w, http.StatusForbidden, "missing required admin header")
		return
	}
	ip := clientIP(r)
	if !s.adminWeb.checkRateLimit(ip) {
		writeJSONError(w, http.StatusTooManyRequests, "too many failed attempts; try again later")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var req struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid json body")
		return
	}
	if !s.adminWeb.verifyPassword(req.Password) {
		s.adminWeb.recordLoginFailure(ip)
		writeJSONError(w, http.StatusUnauthorized, "invalid password")
		return
	}
	s.adminWeb.clearLoginFailures(ip)
	tok, err := s.adminWeb.createSession()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "session error")
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     adminCookieName,
		Value:    tok,
		Path:     "/admin",
		HttpOnly: true,
		Secure:   r.TLS != nil,
		SameSite: http.SameSiteStrictMode,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(adminCookieName); err == nil {
		s.adminWeb.deleteSession(c.Value)
	}
	http.SetCookie(w, &http.Cookie{
		Name:     adminCookieName,
		Value:    "",
		Path:     "/admin",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   r.TLS != nil,
		SameSite: http.SameSiteStrictMode,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

type adminUserSummary struct {
	Name        string `json:"name"`
	VaultsCount int    `json:"vaults_count"`
	TotalBytes  int64  `json:"total_bytes"`
}

func (s *Server) handleAdminStatus(w http.ResponseWriter, _ *http.Request) {
	names, err := s.users.ListUsers()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	outUsers := make([]adminUserSummary, 0, len(names))
	for _, n := range names {
		sum := adminUserSummary{Name: n}
		if st, serr := s.stores.ForUser(n); serr == nil {
			if vaults, verr := st.ListVaults(); verr == nil {
				sum.VaultsCount = len(vaults)
				for _, v := range vaults {
					sum.TotalBytes += v.Size
				}
			}
		}
		outUsers = append(outUsers, sum)
	}

	var ver, host, subnet, verifyCode string
	var maxUsers int
	if s.pair != nil {
		ver = s.pair.Version
		host = s.pair.AdvertiseHost
		subnet = s.pair.Subnet
		maxUsers = s.pair.MaxUsers
		fpUp := strings.ToUpper(s.pair.Fingerprint)
		if len(fpUp) >= 8 {
			verifyCode = fpUp[:4] + "-" + fpUp[4:8]
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"version":        ver,
		"host":           host,
		"subnet":         subnet,
		"verify_code":    verifyCode,
		"allow_register": s.isRegisterAllowed(),
		"max_users":      maxUsers,
		"users":          outUsers,
	})
}

func (s *Server) handleAdminSettings(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var req struct {
		AllowRegister bool `json:"allow_register"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid json body")
		return
	}
	if err := s.setRegisterAllowed(req.AllowRegister); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"allow_register": req.AllowRegister})
}

func (s *Server) handleAdminWebCreateUser(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var req struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid json body")
		return
	}
	name := strings.TrimSpace(req.Name)
	tok, err := s.users.AddUser(name)
	if err != nil {
		s.writeUserError(w, err)
		return
	}
	payload, err := s.buildPairPayload(name, tok)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, payload)
}

func (s *Server) handleAdminWebDeleteUser(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.PathValue("name"))
	if err := s.users.DeleteUser(name); err != nil {
		s.writeUserError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAdminWebPairUser(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.PathValue("name"))
	tok, err := s.users.GetToken(name)
	if err != nil {
		s.writeUserError(w, err)
		return
	}
	payload, err := s.buildPairPayload(name, tok)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, payload)
}

func (s *Server) handleAdminWebRotateToken(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.PathValue("name"))
	tok, err := s.users.RotateToken(name)
	if err != nil {
		s.writeUserError(w, err)
		return
	}
	payload, err := s.buildPairPayload(name, tok)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, payload)
}

type serverSettings struct {
	AllowRegister *bool `json:"allow_register,omitempty"`
}

func loadSettingsAllowRegister(configDir string, fallback bool) bool {
	if configDir == "" {
		return fallback
	}
	b, err := os.ReadFile(filepath.Join(configDir, "settings.json"))
	if err != nil {
		return fallback
	}
	var st serverSettings
	if err := json.Unmarshal(b, &st); err == nil && st.AllowRegister != nil {
		return *st.AllowRegister
	}
	return fallback
}

func saveSettingsAllowRegister(configDir string, allow bool) error {
	if configDir == "" {
		return nil
	}
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(serverSettings{AllowRegister: &allow}, "", "  ")
	if err != nil {
		return err
	}
	p := filepath.Join(configDir, "settings.json")
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}
