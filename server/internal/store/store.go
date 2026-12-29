// Package store provides per-vault mutex-serialized atomic storage, KDBX header validation,
// automatic rolling history snapshots, and conflict isolation on disk.
package store

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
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
	ErrNotFound     = errors.New("not found")
	ErrInvalidID    = errors.New("invalid identifier")
	ErrInvalidKDBX  = errors.New("invalid kdbx file header")
	ErrConflict     = errors.New("version conflict")
	validIDRe       = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$`)
	validConflictRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}\.kdbx$`)
	kdbxMagic       = []byte{0x03, 0xd9, 0xa2, 0x9a}
)

// VaultMeta describes the current canonical state of a vault.
type VaultMeta struct {
	ID             string    `json:"id"`
	SHA256         string    `json:"sha256"`
	Size           int64     `json:"size"`
	ModifiedAt     time.Time `json:"modified_at"`
	UpdatedBy      string    `json:"updated_by"`
	ConflictsCount int       `json:"conflicts_count"`
}

// ConflictInfo describes a pending conflict copy stored on the server.
type ConflictInfo struct {
	Name       string    `json:"name"`
	SHA256     string    `json:"sha256"`
	Size       int64     `json:"size"`
	CreatedAt  time.Time `json:"created_at"`
	DeviceName string    `json:"device_name,omitempty"`
}

// ConflictError is returned when If-Match does not match the current server SHA-256.
type ConflictError struct {
	Current VaultMeta
}

func (e *ConflictError) Error() string {
	return fmt.Sprintf("conflict: current sha256 is %s", e.Current.SHA256)
}

func (e *ConflictError) Unwrap() error {
	return ErrConflict
}

// Store manages vaults, automatic history backups, and conflict copies on disk.
type Store struct {
	rootDir    string
	maxHistory int
	muMap      sync.Mutex
	locks      map[string]*sync.Mutex
}

// New creates a Store rooted at rootDir.
func New(rootDir string, maxHistory int) (*Store, error) {
	if maxHistory <= 0 {
		maxHistory = 50
	}
	for _, sub := range []string{"vaults", "history", "conflicts"} {
		if err := os.MkdirAll(filepath.Join(rootDir, sub), 0o700); err != nil {
			return nil, fmt.Errorf("mkdir %s: %w", sub, err)
		}
	}
	return &Store{
		rootDir:    rootDir,
		maxHistory: maxHistory,
		locks:      make(map[string]*sync.Mutex),
	}, nil
}

// lockFor returns the per-vault mutex, creating it lazily so concurrent operations on
// different databases never block one another.
func (s *Store) lockFor(id string) *sync.Mutex {
	s.muMap.Lock()
	defer s.muMap.Unlock()
	m, ok := s.locks[id]
	if !ok {
		m = &sync.Mutex{}
		s.locks[id] = m
	}
	return m
}

// ValidateVaultID ensures id is a safe path segment (1-64 alphanumeric, '-', or '_').
func ValidateVaultID(id string) error {
	if !validIDRe.MatchString(id) {
		return ErrInvalidID
	}
	return nil
}

// ValidateKDBX checks the 4-byte KeePass 2.x magic signature before accepting an upload.
func ValidateKDBX(data []byte) error {
	if len(data) < 12 || !bytes.Equal(data[:4], kdbxMagic) {
		return ErrInvalidKDBX
	}
	return nil
}

func (s *Store) vaultDir(id string) string     { return filepath.Join(s.rootDir, "vaults", id) }
func (s *Store) vaultFile(id string) string    { return filepath.Join(s.vaultDir(id), "vault.kdbx") }
func (s *Store) metaFile(id string) string     { return filepath.Join(s.vaultDir(id), "meta.json") }
func (s *Store) historyDir(id string) string   { return filepath.Join(s.rootDir, "history", id) }
func (s *Store) conflictsDir(id string) string { return filepath.Join(s.rootDir, "conflicts", id) }

// ListVaults returns metadata for all existing vaults.
func (s *Store) ListVaults() ([]VaultMeta, error) {
	entries, err := os.ReadDir(filepath.Join(s.rootDir, "vaults"))
	if err != nil {
		return nil, err
	}
	out := make([]VaultMeta, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() || ValidateVaultID(e.Name()) != nil {
			continue
		}
		meta, err := s.GetMeta(e.Name())
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				continue
			}
			return nil, err
		}
		out = append(out, meta)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// GetMeta returns the current metadata for a vault.
func (s *Store) GetMeta(id string) (VaultMeta, error) {
	if err := ValidateVaultID(id); err != nil {
		return VaultMeta{}, err
	}
	mu := s.lockFor(id)
	mu.Lock()
	defer mu.Unlock()
	return s.readMetaLocked(id)
}

// GetVault returns the raw KDBX bytes and metadata for a vault.
func (s *Store) GetVault(id string) ([]byte, VaultMeta, error) {
	if err := ValidateVaultID(id); err != nil {
		return nil, VaultMeta{}, err
	}
	mu := s.lockFor(id)
	mu.Lock()
	defer mu.Unlock()

	meta, err := s.readMetaLocked(id)
	if err != nil {
		return nil, VaultMeta{}, err
	}
	data, err := os.ReadFile(s.vaultFile(id))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, VaultMeta{}, ErrNotFound
		}
		return nil, VaultMeta{}, err
	}
	return data, meta, nil
}

// PutVault atomically updates a vault using Compare-And-Swap on ifMatch (SHA-256 or "*" for initial creation).
func (s *Store) PutVault(id string, data []byte, ifMatch string, deviceName string) (VaultMeta, error) {
	if err := ValidateVaultID(id); err != nil {
		return VaultMeta{}, err
	}
	if err := ValidateKDBX(data); err != nil {
		return VaultMeta{}, err
	}

	ifMatch = normalizeETag(ifMatch)
	deviceName = sanitizeDevice(deviceName)

	mu := s.lockFor(id)
	mu.Lock()
	defer mu.Unlock()

	current, err := s.readMetaLocked(id)
	exists := err == nil
	if err != nil && !errors.Is(err, ErrNotFound) {
		return VaultMeta{}, err
	}

	if exists {
		if ifMatch == "" || ifMatch == "*" || ifMatch != current.SHA256 {
			return VaultMeta{}, &ConflictError{Current: current}
		}
	} else {
		// Initial creation: allow "*" or empty If-Match.
		if ifMatch != "" && ifMatch != "*" {
			return VaultMeta{}, &ConflictError{Current: VaultMeta{ID: id}}
		}
	}

	sum := sha256.Sum256(data)
	newHash := hex.EncodeToString(sum[:])

	// Idempotent write if identical content is pushed with matching If-Match.
	if exists && newHash == current.SHA256 {
		return current, nil
	}

	if err := os.MkdirAll(s.vaultDir(id), 0o700); err != nil {
		return VaultMeta{}, err
	}

	// Backup previous version before overwriting.
	if exists {
		if err := s.backupCurrentLocked(id, current); err != nil {
			return VaultMeta{}, fmt.Errorf("backup previous version: %w", err)
		}
	}

	if err := atomicWriteFile(s.vaultFile(id), data, 0o600); err != nil {
		return VaultMeta{}, fmt.Errorf("write vault: %w", err)
	}

	conflictsCount := s.countConflictsLocked(id)
	newMeta := VaultMeta{
		ID:             id,
		SHA256:         newHash,
		Size:           int64(len(data)),
		ModifiedAt:     time.Now().UTC(),
		UpdatedBy:      deviceName,
		ConflictsCount: conflictsCount,
	}
	if err := s.writeMetaLocked(id, newMeta); err != nil {
		return VaultMeta{}, fmt.Errorf("write meta: %w", err)
	}
	return newMeta, nil
}

// AddConflict stores a conflicting KDBX copy under conflicts/<id>/.
func (s *Store) AddConflict(id string, data []byte, deviceName string) (ConflictInfo, error) {
	if err := ValidateVaultID(id); err != nil {
		return ConflictInfo{}, err
	}
	if err := ValidateKDBX(data); err != nil {
		return ConflictInfo{}, err
	}
	deviceName = sanitizeDevice(deviceName)

	mu := s.lockFor(id)
	mu.Lock()
	defer mu.Unlock()

	dir := s.conflictsDir(id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return ConflictInfo{}, err
	}

	sum := sha256.Sum256(data)
	fullHash := hex.EncodeToString(sum[:])
	now := time.Now().UTC()
	name := fmt.Sprintf("%s-%s-%s.kdbx", now.Format("20060102T150405Z"), deviceName, fullHash[:8])

	if err := atomicWriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
		return ConflictInfo{}, err
	}

	return ConflictInfo{
		Name:       name,
		SHA256:     fullHash,
		Size:       int64(len(data)),
		CreatedAt:  now,
		DeviceName: deviceName,
	}, nil
}

// ListConflicts lists all pending conflict files for a vault.
func (s *Store) ListConflicts(id string) ([]ConflictInfo, error) {
	if err := ValidateVaultID(id); err != nil {
		return nil, err
	}
	mu := s.lockFor(id)
	mu.Lock()
	defer mu.Unlock()

	dir := s.conflictsDir(id)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return []ConflictInfo{}, nil
		}
		return nil, err
	}

	out := make([]ConflictInfo, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !validConflictRe.MatchString(e.Name()) {
			continue
		}
		fullPath := filepath.Join(dir, e.Name())
		b, err := os.ReadFile(fullPath)
		if err != nil {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		sum := sha256.Sum256(b)
		out = append(out, ConflictInfo{
			Name:      e.Name(),
			SHA256:    hex.EncodeToString(sum[:]),
			Size:      int64(len(b)),
			CreatedAt: fi.ModTime().UTC(),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// GetConflict reads a specific conflict file.
func (s *Store) GetConflict(id, name string) ([]byte, error) {
	if err := ValidateVaultID(id); err != nil {
		return nil, err
	}
	if !validConflictRe.MatchString(name) {
		return nil, ErrInvalidID
	}
	mu := s.lockFor(id)
	mu.Lock()
	defer mu.Unlock()

	b, err := os.ReadFile(filepath.Join(s.conflictsDir(id), name))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return b, nil
}

// DeleteConflict removes a resolved conflict file.
func (s *Store) DeleteConflict(id, name string) error {
	if err := ValidateVaultID(id); err != nil {
		return err
	}
	if !validConflictRe.MatchString(name) {
		return ErrInvalidID
	}
	mu := s.lockFor(id)
	mu.Lock()
	defer mu.Unlock()

	err := os.Remove(filepath.Join(s.conflictsDir(id), name))
	if err != nil {
		if os.IsNotExist(err) {
			return ErrNotFound
		}
		return err
	}
	return nil
}

func (s *Store) readMetaLocked(id string) (VaultMeta, error) {
	vPath := s.vaultFile(id)
	if _, err := os.Stat(vPath); err != nil {
		if os.IsNotExist(err) {
			return VaultMeta{}, ErrNotFound
		}
		return VaultMeta{}, err
	}

	b, err := os.ReadFile(s.metaFile(id))
	if err != nil {
		if os.IsNotExist(err) {
			// Reconstruct metadata from the vault file on disk if meta.json is missing.
			raw, rerr := os.ReadFile(vPath)
			if rerr != nil {
				return VaultMeta{}, rerr
			}
			fi, _ := os.Stat(vPath)
			sum := sha256.Sum256(raw)
			meta := VaultMeta{
				ID:             id,
				SHA256:         hex.EncodeToString(sum[:]),
				Size:           int64(len(raw)),
				ModifiedAt:     fi.ModTime().UTC(),
				UpdatedBy:      "unknown",
				ConflictsCount: s.countConflictsLocked(id),
			}
			_ = s.writeMetaLocked(id, meta)
			return meta, nil
		}
		return VaultMeta{}, err
	}

	var meta VaultMeta
	if err := json.Unmarshal(b, &meta); err != nil {
		return VaultMeta{}, err
	}
	meta.ConflictsCount = s.countConflictsLocked(id)
	return meta, nil
}

func (s *Store) writeMetaLocked(id string, meta VaultMeta) error {
	b, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	return atomicWriteFile(s.metaFile(id), b, 0o600)
}

func (s *Store) backupCurrentLocked(id string, current VaultMeta) error {
	hDir := s.historyDir(id)
	if err := os.MkdirAll(hDir, 0o700); err != nil {
		return err
	}
	raw, err := os.ReadFile(s.vaultFile(id))
	if err != nil {
		return err
	}
	short := current.SHA256
	if len(short) > 8 {
		short = short[:8]
	}
	name := fmt.Sprintf("%s-%s.kdbx", time.Now().UTC().Format("20060102T150405.000Z"), short)
	if err := atomicWriteFile(filepath.Join(hDir, name), raw, 0o600); err != nil {
		return err
	}
	return s.pruneHistoryLocked(hDir)
}

func (s *Store) pruneHistoryLocked(hDir string) error {
	entries, err := os.ReadDir(hDir)
	if err != nil {
		return err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".kdbx") {
			names = append(names, e.Name())
		}
	}
	if len(names) <= s.maxHistory {
		return nil
	}
	sort.Strings(names)
	toDelete := len(names) - s.maxHistory
	for i := 0; i < toDelete; i++ {
		_ = os.Remove(filepath.Join(hDir, names[i]))
	}
	return nil
}

func (s *Store) countConflictsLocked(id string) int {
	entries, err := os.ReadDir(s.conflictsDir(id))
	if err != nil {
		return 0
	}
	count := 0
	for _, e := range entries {
		if !e.IsDir() && validConflictRe.MatchString(e.Name()) {
			count++
		}
	}
	return count
}

func atomicWriteFile(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	// os.CreateTemp already creates the file with mode 0600. Calling fchmod(0600)
	// again is redundant on standard Linux and strips inherited ACLs on Synology DSM
	// shared folders, breaking non-root host backups (e.g. rsync).
	if perm != 0o600 {
		if err := tmp.Chmod(perm); err != nil {
			_ = tmp.Close()
			return err
		}
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func normalizeETag(v string) string {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(v, "W/")
	v = strings.Trim(v, `"`)
	return strings.ToLower(v)
}

func sanitizeDevice(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "unknown"
	}
	var b strings.Builder
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
		if b.Len() >= 32 {
			break
		}
	}
	if b.Len() == 0 {
		return "unknown"
	}
	return b.String()
}
