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

type pinsFile struct {
	Pins map[string]pinRecord `json:"pins"` // username -> active single-use PIN
}

// PinManager manages concurrent per-user single-use pairing PINs stored in configDir/pair.pin.
type PinManager struct {
	path string
	mu   sync.Mutex
}

// NewPinManager creates a PinManager backed by configDir/pair.pin.
func NewPinManager(configDir string) *PinManager {
	return &PinManager{path: filepath.Join(configDir, "pair.pin")}
}

// GenerateForUser creates a new 8-character single-use PIN (XXXX-XXXX) bound to a specific user,
// without disturbing active PINs issued for other users.
func (pm *PinManager) GenerateForUser(user string, ttl time.Duration) (string, time.Time, error) {
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	user = strings.TrimSpace(user)
	if user == "" {
		user = "default"
	}
	pin, err := randomPin()
	if err != nil {
		return "", time.Time{}, err
	}

	pm.mu.Lock()
	defer pm.mu.Unlock()

	pf := pm.loadLocked()
	pf.Pins[user] = pinRecord{
		User:      user,
		PIN:       pin,
		ExpiresAt: time.Now().UTC().Add(ttl),
		Attempts:  0,
	}
	if err := pm.saveLocked(pf); err != nil {
		return "", time.Time{}, err
	}
	return pin, pf.Pins[user].ExpiresAt, nil
}

// Consume validates a submitted PIN in constant time against all active user PINs
// and returns the bound username on match, immediately revoking that PIN.
func (pm *PinManager) Consume(submitted string) (string, error) {
	norm := normalizePin(submitted)
	if len(norm) != 8 {
		return "", errors.New("invalid PIN format")
	}

	pm.mu.Lock()
	defer pm.mu.Unlock()

	pf := pm.loadLocked()
	if len(pf.Pins) == 0 {
		return "", errors.New("no active pairing PIN")
	}

	matchedUser := ""
	for u, rec := range pf.Pins {
		expected := normalizePin(rec.PIN)
		if len(expected) == len(norm) && subtle.ConstantTimeCompare([]byte(norm), []byte(expected)) == 1 {
			matchedUser = u
		}
	}

	if matchedUser != "" {
		delete(pf.Pins, matchedUser)
		_ = pm.saveLocked(pf)
		return matchedUser, nil
	}

	// Increment failed attempt counter across active PINs and revoke any exceeding maxPinAttempts.
	revokedAny := false
	for u, rec := range pf.Pins {
		rec.Attempts++
		if rec.Attempts >= maxPinAttempts {
			delete(pf.Pins, u)
			revokedAny = true
		} else {
			pf.Pins[u] = rec
		}
	}
	_ = pm.saveLocked(pf)
	if revokedAny && len(pf.Pins) == 0 {
		return "", errors.New("too many failed PIN attempts; PIN revoked")
	}
	return "", errors.New("invalid PIN")
}

func (pm *PinManager) loadLocked() pinsFile {
	pf := pinsFile{Pins: make(map[string]pinRecord)}
	b, err := os.ReadFile(pm.path)
	if err != nil {
		return pf
	}
	if err := json.Unmarshal(b, &pf); err != nil || pf.Pins == nil {
		pf.Pins = make(map[string]pinRecord)
	}
	now := time.Now().UTC()
	for u, rec := range pf.Pins {
		if now.After(rec.ExpiresAt) {
			delete(pf.Pins, u)
		}
	}
	return pf
}

func (pm *PinManager) saveLocked(pf pinsFile) error {
	if len(pf.Pins) == 0 {
		_ = os.Remove(pm.path)
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(pm.path), 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(pf)
	if err != nil {
		return err
	}
	tmp := pm.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, pm.path)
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
