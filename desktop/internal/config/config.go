package config

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const DefaultPort = "8443"

// Config holds the desktop configuration under UserConfigDir()/keesync/config.json.
// Supports multiple databases mapped as dbID -> absolute local .kdbx path.
type Config struct {
	Host        string            `json:"host"`
	Fingerprint string            `json:"fingerprint"`
	Token       string            `json:"token"`
	Subnet      string            `json:"subnet,omitempty"`
	DefaultDir  string            `json:"default_dir,omitempty"`
	Databases   map[string]string `json:"databases"` // dbID -> local .kdbx path
	DeviceName  string            `json:"device_name"`

	// Legacy single-DB fields kept only for seamless migration of existing config.json.
	VaultID   string `json:"vault_id,omitempty"`
	LocalFile string `json:"local_file,omitempty"`
}

// DBState tracks sync baseline and conflict status for a single database.
type DBState struct {
	BaseSHA256       string    `json:"base_sha256"`
	LastSyncAt       time.Time `json:"last_sync_at"`
	LastConflictName string    `json:"last_conflict_name,omitempty"`
}

// State tracks per-database sync state.
type State struct {
	Databases map[string]DBState `json:"databases"`

	// Legacy single-DB fields for migration.
	BaseSHA256 string    `json:"base_sha256,omitempty"`
	LastSyncAt time.Time `json:"last_sync_at,omitempty"`
}

// PairingInfo represents the parsed keesync://pair?... URI.
type PairingInfo struct {
	Host        string
	Fingerprint string // 64-char lowercase hex SHA-256
	Token       string
	Subnet      string
}

// NormalizeHost ensures host has a port (defaulting to :8443) and strips any http(s):// prefix.
func NormalizeHost(raw string) string {
	h := strings.TrimSpace(raw)
	h = strings.TrimPrefix(strings.TrimPrefix(h, "https://"), "http://")
	h = strings.TrimRight(h, "/")
	if h == "" {
		return ""
	}
	if _, _, err := net.SplitHostPort(h); err == nil {
		return h
	}
	return net.JoinHostPort(strings.Trim(h, "[]"), DefaultPort)
}

// ParsePairingURI parses both compact (h/f/t/s) and legacy (host/fp/token/subnet) keesync://pair URIs.
func ParsePairingURI(raw string) (*PairingInfo, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, fmt.Errorf("invalid pairing uri: %w", err)
	}
	if u.Scheme != "keesync" || u.Host != "pair" {
		return nil, errors.New("pairing uri must start with keesync://pair?")
	}
	q := u.Query()
	host := NormalizeHost(firstNonEmpty(q.Get("h"), q.Get("host")))
	fpRaw := strings.TrimSpace(firstNonEmpty(q.Get("f"), q.Get("fp")))
	token := strings.TrimSpace(firstNonEmpty(q.Get("t"), q.Get("token")))
	subnet := strings.TrimSpace(firstNonEmpty(q.Get("s"), q.Get("subnet")))

	fpHex, err := decodeFingerprintToHex(fpRaw)
	if err != nil {
		return nil, err
	}
	if host == "" || token == "" {
		return nil, errors.New("pairing uri missing required fields (host, fingerprint, token)")
	}
	return &PairingInfo{
		Host:        host,
		Fingerprint: fpHex,
		Token:       token,
		Subnet:      subnet,
	}, nil
}

func decodeFingerprintToHex(raw string) (string, error) {
	if len(raw) == 64 {
		if _, err := hex.DecodeString(raw); err == nil {
			return strings.ToLower(raw), nil
		}
	}
	if b, err := base64.RawURLEncoding.DecodeString(raw); err == nil && len(b) == 32 {
		return hex.EncodeToString(b), nil
	}
	return "", errors.New("invalid certificate fingerprint in pairing uri")
}

func firstNonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

// SortedDatabaseIDs returns configured database IDs in stable alphabetical order.
func (c *Config) SortedDatabaseIDs() []string {
	ids := make([]string, 0, len(c.Databases))
	for k := range c.Databases {
		ids = append(ids, k)
	}
	sort.Strings(ids)
	return ids
}

// EffectiveDefaultDir returns the folder used when adding new databases from the server.
func (c *Config) EffectiveDefaultDir() string {
	if strings.TrimSpace(c.DefaultDir) != "" {
		return c.DefaultDir
	}
	for _, p := range c.Databases {
		if p != "" {
			return filepath.Dir(p)
		}
	}
	if h, err := os.UserHomeDir(); err == nil {
		return filepath.Join(h, "KeePass")
	}
	return "."
}

func Dir() (string, error) {
	if override := strings.TrimSpace(os.Getenv("KP_CONFIG_DIR")); override != "" {
		return override, nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "keesync"), nil
}

func ConfigPath() (string, error) {
	d, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "config.json"), nil
}

func StatePath() (string, error) {
	d, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "state.json"), nil
}

func LogPath() (string, error) {
	d, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "sync.log"), nil
}

func SaveConfig(cfg *Config) error {
	p, err := ConfigPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	clean := *cfg
	clean.Host = NormalizeHost(clean.Host)
	if clean.Databases == nil {
		clean.Databases = map[string]string{}
	}
	if clean.VaultID != "" && clean.LocalFile != "" && len(clean.Databases) == 0 {
		clean.Databases[clean.VaultID] = clean.LocalFile
	}
	clean.VaultID = ""
	clean.LocalFile = ""
	b, err := json.MarshalIndent(&clean, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(p, b, 0o600)
}

func LoadConfig() (*Config, error) {
	p, err := ConfigPath()
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	var cfg Config
	if err := json.Unmarshal(b, &cfg); err != nil {
		return nil, err
	}
	cfg.Host = NormalizeHost(cfg.Host)
	if cfg.Databases == nil {
		cfg.Databases = map[string]string{}
	}
	if cfg.VaultID != "" && cfg.LocalFile != "" && len(cfg.Databases) == 0 {
		cfg.Databases[cfg.VaultID] = cfg.LocalFile
	}
	return &cfg, nil
}

func ClearConfig() error {
	if p, err := ConfigPath(); err == nil {
		_ = os.Remove(p)
	}
	if p, err := StatePath(); err == nil {
		_ = os.Remove(p)
	}
	return nil
}

func SaveState(st *State) error {
	p, err := StatePath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	if st.Databases == nil {
		st.Databases = map[string]DBState{}
	}
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(p, b, 0o600)
}

func LoadState() (*State, error) {
	p, err := StatePath()
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			return &State{Databases: map[string]DBState{}}, nil
		}
		return nil, err
	}
	var st State
	if err := json.Unmarshal(b, &st); err != nil {
		return nil, err
	}
	if st.Databases == nil {
		st.Databases = map[string]DBState{}
	}
	if st.BaseSHA256 != "" && len(st.Databases) == 0 {
		st.Databases["main"] = DBState{BaseSHA256: st.BaseSHA256, LastSyncAt: st.LastSyncAt}
		st.BaseSHA256 = ""
	}
	return &st, nil
}

// Persistent ring-buffer log shared by daemon and GUI (last 100 lines).
var logMu sync.Mutex

func AppendLog(level, tag, message string) {
	p, err := LogPath()
	if err != nil {
		return
	}
	entry := fmt.Sprintf("%s [%s] %s: %s", time.Now().Format("01-02 15:04:05"), level, tag, message)
	logMu.Lock()
	defer logMu.Unlock()
	_ = os.MkdirAll(filepath.Dir(p), 0o700)
	var lines []string
	if b, err := os.ReadFile(p); err == nil {
		for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
			if l != "" {
				lines = append(lines, l)
			}
		}
	}
	lines = append(lines, entry)
	if len(lines) > 100 {
		lines = lines[len(lines)-100:]
	}
	_ = os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o600)
}

func ReadLogs() []string {
	p, err := LogPath()
	if err != nil {
		return nil
	}
	logMu.Lock()
	defer logMu.Unlock()
	b, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	var out []string
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if l != "" {
			out = append(out, l)
		}
	}
	return out
}

func ClearLogs() {
	if p, err := LogPath(); err == nil {
		logMu.Lock()
		defer logMu.Unlock()
		_ = os.Remove(p)
	}
}
