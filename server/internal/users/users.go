// Package users manages isolated multi-user bearer tokens stored in users.json with mtime-based hot reload.
package users

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidUser  = errors.New("invalid username (use 1-32 alphanumeric, '-', '_')")
	ErrUserExists   = errors.New("user already exists")
	ErrUserNotFound = errors.New("user not found")
	ErrMaxUsers     = errors.New("maximum number of users reached")
	validUserRe     = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,31}$`)
)

type usersFile struct {
	Users map[string]string `json:"users"` // username -> bearer token
}

// Manager stores and authenticates per-user bearer tokens in configDir/users.json.
// Automatically reloads when modified on disk so CLI commands take effect without restarting.
type Manager struct {
	path      string
	mu        sync.Mutex
	cached    map[string]string
	lastMtime time.Time
}

// NewManager creates a user Manager backed by configDir/users.json.
func NewManager(configDir string) *Manager {
	return &Manager{
		path:   filepath.Join(configDir, "users.json"),
		cached: make(map[string]string),
	}
}

// ValidateUsername verifies that name is a safe 1-32 character identifier.
func ValidateUsername(name string) error {
	if !validUserRe.MatchString(name) {
		return ErrInvalidUser
	}
	return nil
}

// EnsureDefaultUser ensures defaultUser exists (creating it if missing, or updating its token if overrideToken is set).
func (m *Manager) EnsureDefaultUser(defaultUser, overrideToken string) (string, error) {
	if strings.TrimSpace(defaultUser) == "" {
		defaultUser = "default"
	}
	if err := ValidateUsername(defaultUser); err != nil {
		return "", err
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.reloadLocked(); err != nil {
		return "", err
	}

	if tok, ok := m.cached[defaultUser]; ok && tok != "" {
		if overrideToken != "" && overrideToken != tok {
			m.cached[defaultUser] = overrideToken
			if err := m.saveLocked(); err != nil {
				return "", err
			}
			return overrideToken, nil
		}
		return tok, nil
	}

	tok := strings.TrimSpace(overrideToken)
	if tok == "" {
		var err error
		tok, err = generateToken()
		if err != nil {
			return "", err
		}
	}
	m.cached[defaultUser] = tok
	if err := m.saveLocked(); err != nil {
		return "", err
	}
	return tok, nil
}

// AddUser creates a new isolated user with a fresh 192-bit bearer token (case-insensitive uniqueness).
func (m *Manager) AddUser(name string) (string, error) {
	return m.AddUserWithLimit(name, 0)
}

// AddUserWithLimit creates a new isolated user enforcing case-insensitive uniqueness and an optional maxUsers cap.
func (m *Manager) AddUserWithLimit(name string, maxUsers int) (string, error) {
	if err := ValidateUsername(name); err != nil {
		return "", err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.reloadLocked(); err != nil {
		return "", err
	}
	for existing := range m.cached {
		if strings.EqualFold(existing, name) {
			return "", ErrUserExists
		}
	}
	if maxUsers > 0 && len(m.cached) >= maxUsers {
		return "", ErrMaxUsers
	}
	tok, err := generateToken()
	if err != nil {
		return "", err
	}
	m.cached[name] = tok
	if err := m.saveLocked(); err != nil {
		return "", err
	}
	return tok, nil
}

// DeleteUser removes a user from users.json.
func (m *Manager) DeleteUser(name string) error {
	if err := ValidateUsername(name); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.reloadLocked(); err != nil {
		return err
	}
	if _, ok := m.cached[name]; !ok {
		return ErrUserNotFound
	}
	delete(m.cached, name)
	return m.saveLocked()
}

// RotateToken revokes an existing user's bearer token and generates a fresh 192-bit token.
func (m *Manager) RotateToken(name string) (string, error) {
	if err := ValidateUsername(name); err != nil {
		return "", err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.reloadLocked(); err != nil {
		return "", err
	}
	if _, ok := m.cached[name]; !ok {
		return "", ErrUserNotFound
	}
	tok, err := generateToken()
	if err != nil {
		return "", err
	}
	m.cached[name] = tok
	if err := m.saveLocked(); err != nil {
		return "", err
	}
	return tok, nil
}

// GetToken returns the bearer token for an existing user.
func (m *Manager) GetToken(name string) (string, error) {
	if err := ValidateUsername(name); err != nil {
		return "", err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.reloadLocked(); err != nil {
		return "", err
	}
	tok, ok := m.cached[name]
	if !ok {
		return "", ErrUserNotFound
	}
	return tok, nil
}

// ListUsers returns all configured usernames sorted alphabetically.
func (m *Manager) ListUsers() ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.reloadLocked(); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(m.cached))
	for u := range m.cached {
		out = append(out, u)
	}
	sort.Strings(out)
	return out, nil
}

// Authenticate resolves a bearer token to its owning username using constant-time comparison.
func (m *Manager) Authenticate(bearer string) (string, bool) {
	if bearer == "" {
		return "", false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	_ = m.reloadLocked()

	matchedUser := ""
	for user, tok := range m.cached {
		if len(tok) == len(bearer) && subtle.ConstantTimeCompare([]byte(tok), []byte(bearer)) == 1 {
			matchedUser = user
		}
	}
	return matchedUser, matchedUser != ""
}

func (m *Manager) reloadLocked() error {
	fi, err := os.Stat(m.path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if !fi.ModTime().After(m.lastMtime) && len(m.cached) > 0 {
		return nil
	}
	b, err := os.ReadFile(m.path)
	if err != nil {
		return err
	}
	var uf usersFile
	if err := json.Unmarshal(b, &uf); err != nil {
		return fmt.Errorf("parse users.json: %w", err)
	}
	if uf.Users == nil {
		uf.Users = make(map[string]string)
	}
	m.cached = uf.Users
	m.lastMtime = fi.ModTime()
	return nil
}

func (m *Manager) saveLocked() error {
	if err := os.MkdirAll(filepath.Dir(m.path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(usersFile{Users: m.cached}, "", "  ")
	if err != nil {
		return err
	}
	tmp := m.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, m.path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if fi, err := os.Stat(m.path); err == nil {
		m.lastMtime = fi.ModTime()
	}
	return nil
}

func generateToken() (string, error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}
