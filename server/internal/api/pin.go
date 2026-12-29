package api

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	pinAlphabet    = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ" // Excludes 0/O/1/I to avoid visual confusion
	maxPinAttempts = 5
)

type pinRecord struct {
	User      string    `json:"user"`
	PIN       string    `json:"pin"`
	ExpiresAt time.Time `json:"expires_at"`
	Attempts  int       `json:"attempts"`
}

// PinManager manages single-use, short-lived per-user pairing PINs stored in configDir/pair.pin.
type PinManager struct {
	path string
	mu   sync.Mutex
}

// NewPinManager creates a PinManager backed by configDir/pair.pin.
func NewPinManager(configDir string) *PinManager {
	return &PinManager{path: filepath.Join(configDir, "pair.pin")}
}

// GenerateForUser creates a new 8-character single-use PIN (XXXX-XXXX) bound to a specific user.
func (pm *PinManager) GenerateForUser(user string, ttl time.Duration) (string, time.Time, error) {
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	if strings.TrimSpace(user) == "" {
		user = "default"
	}
	pin, err := randomPin()
	if err != nil {
		return "", time.Time{}, err
	}
	rec := pinRecord{
		User:      user,
		PIN:       pin,
		ExpiresAt: time.Now().UTC().Add(ttl),
		Attempts:  0,
	}
	pm.mu.Lock()
	defer pm.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(pm.path), 0o700); err != nil {
		return "", time.Time{}, err
	}
	b, _ := json.Marshal(rec)
	if err := os.WriteFile(pm.path, b, 0o600); err != nil {
		return "", time.Time{}, err
	}
	return pin, rec.ExpiresAt, nil
}

// Consume validates a submitted PIN in constant time and returns the bound username.
func (pm *PinManager) Consume(submitted string) (string, error) {
	norm := normalizePin(submitted)
	if len(norm) != 8 {
		return "", errors.New("invalid PIN format")
	}

	pm.mu.Lock()
	defer pm.mu.Unlock()

	b, err := os.ReadFile(pm.path)
	if err != nil {
		return "", errors.New("no active pairing PIN (run 'keesync-server -pair-pin -user <name>' on server)")
	}
	var rec pinRecord
	if err := json.Unmarshal(b, &rec); err != nil {
		_ = os.Remove(pm.path)
		return "", errors.New("corrupted pairing PIN")
	}
	if time.Now().UTC().After(rec.ExpiresAt) {
		_ = os.Remove(pm.path)
		return "", errors.New("pairing PIN expired")
	}

	expected := normalizePin(rec.PIN)
	if subtle.ConstantTimeCompare([]byte(norm), []byte(expected)) != 1 {
		rec.Attempts++
		if rec.Attempts >= maxPinAttempts {
			_ = os.Remove(pm.path)
			return "", errors.New("too many failed PIN attempts; PIN revoked")
		}
		nb, _ := json.Marshal(rec)
		_ = os.WriteFile(pm.path, nb, 0o600)
		return "", errors.New("invalid PIN")
	}

	// Single-use: remove immediately on success.
	_ = os.Remove(pm.path)
	if rec.User == "" {
		return "default", nil
	}
	return rec.User, nil
}

// randomPin generates a cryptographically random 8-character PIN formatted as XXXX-XXXX.
func randomPin() (string, error) {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	out := make([]byte, 9)
	for i := 0; i < 4; i++ {
		out[i] = pinAlphabet[int(buf[i])%len(pinAlphabet)]
	}
	out[4] = '-'
	for i := 4; i < 8; i++ {
		out[i+1] = pinAlphabet[int(buf[i])%len(pinAlphabet)]
	}
	return string(out), nil
}

// normalizePin uppercases and strips separators so user input matches regardless of hyphens or spaces.
func normalizePin(s string) string {
	s = strings.ToUpper(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, "-", "")
	s = strings.ReplaceAll(s, " ", "")
	return s
}
