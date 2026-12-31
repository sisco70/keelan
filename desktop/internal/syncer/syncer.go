// Package syncer implements compare-and-swap (CAS) synchronization between local .kdbx files
// and keesync-server, including atomic writes and keepassxc-cli conflict resolution.
package syncer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"keesync/desktop/internal/client"
	"keesync/desktop/internal/config"
)

var kdbxMagic = []byte{0x03, 0xd9, 0xa2, 0x9a}

// SyncOutcome describes the result of synchronizing a single database.
type SyncOutcome string

const (
	OutcomeUpToDate SyncOutcome = "up_to_date"
	OutcomePulled   SyncOutcome = "pulled"
	OutcomePushed   SyncOutcome = "pushed"
	OutcomeConflict SyncOutcome = "conflict"
	OutcomeOffline  SyncOutcome = "offline"
)

// SyncResult captures the outcome, local/remote SHA-256 digests, and conflict metadata for a sync pass.
type SyncResult struct {
	DatabaseID    string
	Outcome       SyncOutcome
	LocalSHA256   string
	RemoteSHA256  string
	ConflictFile  string
	PendingRemote int
}

// Syncer coordinates multi-database synchronization using a pinned HTTPS client and local config/state.
type Syncer struct {
	cfg *config.Config
	cli *client.Client
}

// New creates a Syncer bound to the given desktop configuration.
func New(cfg *config.Config) *Syncer {
	return &Syncer{
		cfg: cfg,
		cli: client.New(cfg.Host, cfg.Fingerprint, cfg.Token, 10*time.Second),
	}
}

// ConflictsDir returns the directory alongside localFile where downloaded conflict copies are stored.
func (s *Syncer) ConflictsDir(localFile string) string {
	return filepath.Join(filepath.Dir(localFile), "conflicts")
}

// DiscoverServerDatabases returns all database IDs available on the server for this user.
func (s *Syncer) DiscoverServerDatabases(ctx context.Context) ([]string, error) {
	return s.cli.ListVaults(ctx)
}

// CheckReachable performs a quick health check against the server.
func (s *Syncer) CheckReachable(ctx context.Context) bool {
	pctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	return s.cli.Health(pctx) == nil
}

// SyncAll synchronizes all configured databases in one pass.
func (s *Syncer) SyncAll(ctx context.Context) ([]SyncResult, error) {
	if !s.CheckReachable(ctx) {
		return []SyncResult{{Outcome: OutcomeOffline}}, nil
	}
	ids := s.cfg.SortedDatabaseIDs()
	results := make([]SyncResult, 0, len(ids))
	for _, id := range ids {
		res, err := s.SyncDatabase(ctx, id)
		if err != nil {
			config.AppendLog("ERR", id, err.Error())
			return results, err
		}
		results = append(results, res)
	}
	return results, nil
}

// SyncOnce syncs the first configured database (kept for backward compatibility in tests/single-DB calls).
func (s *Syncer) SyncOnce(ctx context.Context) (SyncResult, error) {
	ids := s.cfg.SortedDatabaseIDs()
	if len(ids) == 0 {
		return SyncResult{Outcome: OutcomeUpToDate}, nil
	}
	if !s.CheckReachable(ctx) {
		return SyncResult{DatabaseID: ids[0], Outcome: OutcomeOffline}, nil
	}
	return s.SyncDatabase(ctx, ids[0])
}

// SyncDatabase performs a full consistent CAS sync for a single database ID.
func (s *Syncer) SyncDatabase(ctx context.Context, dbID string) (SyncResult, error) {
	localFile, ok := s.cfg.Databases[dbID]
	if !ok || localFile == "" {
		return SyncResult{}, fmt.Errorf("database %q is not configured", dbID)
	}

	st, err := config.LoadState()
	if err != nil {
		return SyncResult{}, err
	}
	dbState := st.Databases[dbID]

	localData, localHash, localExists, err := readLocalKDBX(localFile)
	if err != nil {
		return SyncResult{}, err
	}

	remoteMeta, err := s.cli.GetMeta(ctx, dbID)
	remoteExists := err == nil
	if err != nil && !errors.Is(err, client.ErrNotFound) {
		return SyncResult{}, err
	}

	if !localExists && !remoteExists {
		return SyncResult{DatabaseID: dbID, Outcome: OutcomeUpToDate}, nil
	}

	if localExists && !remoteExists {
		meta, err := s.cli.UploadVault(ctx, dbID, localData, "*", s.cfg.DeviceName)
		if err != nil {
			return SyncResult{}, err
		}
		dbState.BaseSHA256 = meta.SHA256
		dbState.LastSyncAt = time.Now().UTC()
		dbState.LastConflictName = ""
		st.Databases[dbID] = dbState
		_ = config.SaveState(st)
		config.AppendLog("INFO", dbID, "PUSHED initial ("+meta.SHA256[:8]+")")
		return SyncResult{DatabaseID: dbID, Outcome: OutcomePushed, LocalSHA256: meta.SHA256, RemoteSHA256: meta.SHA256}, nil
	}

	if !localExists {
		if err := s.pullToLocal(ctx, dbID, localFile, st); err != nil {
			return SyncResult{}, err
		}
		s.syncPendingConflicts(ctx, dbID, localFile)
		cur := st.Databases[dbID]
		config.AppendLog("INFO", dbID, "PULLED initial ("+cur.BaseSHA256[:8]+")")
		return SyncResult{
			DatabaseID:    dbID,
			Outcome:       OutcomePulled,
			LocalSHA256:   cur.BaseSHA256,
			RemoteSHA256:  cur.BaseSHA256,
			PendingRemote: remoteMeta.ConflictsCount,
		}, nil
	}

	if localHash == remoteMeta.SHA256 {
		if dbState.BaseSHA256 != localHash {
			dbState.BaseSHA256 = localHash
			dbState.LastSyncAt = time.Now().UTC()
			dbState.LastConflictName = ""
			st.Databases[dbID] = dbState
			_ = config.SaveState(st)
		}
		s.syncPendingConflicts(ctx, dbID, localFile)
		return SyncResult{
			DatabaseID:    dbID,
			Outcome:       OutcomeUpToDate,
			LocalSHA256:   localHash,
			RemoteSHA256:  remoteMeta.SHA256,
			PendingRemote: remoteMeta.ConflictsCount,
		}, nil
	}

	localChanged := dbState.BaseSHA256 == "" || localHash != dbState.BaseSHA256
	remoteChanged := dbState.BaseSHA256 == "" || remoteMeta.SHA256 != dbState.BaseSHA256

	if !localChanged && remoteChanged {
		if err := s.pullToLocal(ctx, dbID, localFile, st); err != nil {
			return SyncResult{}, err
		}
		s.syncPendingConflicts(ctx, dbID, localFile)
		cur := st.Databases[dbID]
		config.AppendLog("INFO", dbID, "PULLED ("+cur.BaseSHA256[:8]+")")
		return SyncResult{
			DatabaseID:    dbID,
			Outcome:       OutcomePulled,
			LocalSHA256:   cur.BaseSHA256,
			RemoteSHA256:  cur.BaseSHA256,
			PendingRemote: remoteMeta.ConflictsCount,
		}, nil
	}

	if localChanged && !remoteChanged {
		meta, err := s.cli.UploadVault(ctx, dbID, localData, dbState.BaseSHA256, s.cfg.DeviceName)
		if err == nil {
			dbState.BaseSHA256 = meta.SHA256
			dbState.LastSyncAt = time.Now().UTC()
			dbState.LastConflictName = ""
			st.Databases[dbID] = dbState
			_ = config.SaveState(st)
			s.syncPendingConflicts(ctx, dbID, localFile)
			config.AppendLog("INFO", dbID, "PUSHED ("+meta.SHA256[:8]+")")
			return SyncResult{
				DatabaseID:    dbID,
				Outcome:       OutcomePushed,
				LocalSHA256:   meta.SHA256,
				RemoteSHA256:  meta.SHA256,
				PendingRemote: meta.ConflictsCount,
			}, nil
		}
		if !errors.Is(err, client.ErrConflict) {
			return SyncResult{}, err
		}
	}

	// Zero-Knowledge conflict handling
	info, err := s.cli.UploadConflict(ctx, dbID, localData, s.cfg.DeviceName)
	if err != nil {
		return SyncResult{}, fmt.Errorf("upload conflict copy: %w", err)
	}
	if err := os.MkdirAll(s.ConflictsDir(localFile), 0o700); err == nil {
		_ = atomicWriteFile(filepath.Join(s.ConflictsDir(localFile), info.Name), localData, 0o600)
	}
	if err := s.pullToLocal(ctx, dbID, localFile, st); err != nil {
		return SyncResult{}, fmt.Errorf("pull canonical after conflict: %w", err)
	}
	cur := st.Databases[dbID]
	cur.LastConflictName = info.Name
	st.Databases[dbID] = cur
	_ = config.SaveState(st)
	s.syncPendingConflicts(ctx, dbID, localFile)
	config.AppendLog("WARN", dbID, "CONFLICT saved as "+info.Name)
	return SyncResult{
		DatabaseID:    dbID,
		Outcome:       OutcomeConflict,
		LocalSHA256:   cur.BaseSHA256,
		RemoteSHA256:  cur.BaseSHA256,
		ConflictFile:  info.Name,
		PendingRemote: remoteMeta.ConflictsCount + 1,
	}, nil
}

// ImportFromFile copies a validated .kdbx file over the local DB path and triggers a sync.
func (s *Syncer) ImportFromFile(ctx context.Context, dbID, srcPath string) (SyncResult, error) {
	dstPath, ok := s.cfg.Databases[dbID]
	if !ok || dstPath == "" {
		return SyncResult{}, fmt.Errorf("database %q not configured", dbID)
	}
	data, _, exists, err := readLocalKDBX(srcPath)
	if err != nil || !exists {
		return SyncResult{}, fmt.Errorf("selected file is not a valid KeePass (.kdbx) database")
	}
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o700); err != nil {
		return SyncResult{}, err
	}
	if err := atomicWriteFile(dstPath, data, 0o600); err != nil {
		return SyncResult{}, err
	}
	config.AppendLog("INFO", dbID, fmt.Sprintf("Imported from %s (%d bytes)", filepath.Base(srcPath), len(data)))
	if !s.CheckReachable(ctx) {
		return SyncResult{DatabaseID: dbID, Outcome: OutcomeOffline}, nil
	}
	return s.SyncDatabase(ctx, dbID)
}

// ExportToFile copies the local .kdbx database to a destination backup file.
func (s *Syncer) ExportToFile(dbID, dstPath string) error {
	srcPath, ok := s.cfg.Databases[dbID]
	if !ok || srcPath == "" {
		return fmt.Errorf("database %q not configured", dbID)
	}
	data, err := os.ReadFile(srcPath)
	if err != nil {
		return err
	}
	if err := atomicWriteFile(dstPath, data, 0o600); err != nil {
		return err
	}
	config.AppendLog("INFO", dbID, fmt.Sprintf("Exported to %s (%d bytes)", filepath.Base(dstPath), len(data)))
	return nil
}

func findKeepassXCCLI() (string, error) {
	if p, err := exec.LookPath("keepassxc-cli"); err == nil {
		return p, nil
	}
	var candidates []string
	switch runtime.GOOS {
	case "windows":
		candidates = []string{
			filepath.Join(os.Getenv("ProgramFiles"), "KeePassXC", "keepassxc-cli.exe"),
			filepath.Join(os.Getenv("ProgramFiles(x86)"), "KeePassXC", "keepassxc-cli.exe"),
		}
	case "darwin":
		candidates = []string{
			"/Applications/KeePassXC.app/Contents/MacOS/keepassxc-cli",
		}
	}
	for _, c := range candidates {
		if c != "" {
			if _, err := os.Stat(c); err == nil {
				return c, nil
			}
		}
	}
	return "", errors.New("keepassxc-cli not found in PATH; install KeePassXC or merge manually via KeePassXC GUI")
}

// ResolveInteractive merges pending conflicts via keepassxc-cli for all configured databases.
func (s *Syncer) ResolveInteractive(ctx context.Context) error {
	cliBin, err := findKeepassXCCLI()
	if err != nil {
		return err
	}

	if _, err := s.SyncAll(ctx); err != nil {
		return err
	}

	for _, dbID := range s.cfg.SortedDatabaseIDs() {
		localFile := s.cfg.Databases[dbID]
		conflicts, err := s.cli.ListConflicts(ctx, dbID)
		if err != nil {
			return err
		}
		if len(conflicts) == 0 {
			continue
		}
		cDir := s.ConflictsDir(localFile)
		if err := os.MkdirAll(cDir, 0o700); err != nil {
			return err
		}
		for _, c := range conflicts {
			localConflictPath := filepath.Join(cDir, c.Name)
			data, err := s.cli.DownloadConflict(ctx, dbID, c.Name)
			if err != nil {
				return fmt.Errorf("download conflict %s: %w", c.Name, err)
			}
			if err := atomicWriteFile(localConflictPath, data, 0o600); err != nil {
				return err
			}
			fmt.Printf("\nMerging conflict %s into %s via keepassxc-cli...\n", c.Name, localFile)
			cmd := exec.CommandContext(ctx, cliBin, "merge", "-s", localFile, localConflictPath)
			cmd.Stdin = os.Stdin
			cmd.Stdout = os.Stdout
			cmd.Stderr = os.Stderr
			if err := cmd.Run(); err != nil {
				return fmt.Errorf("keepassxc-cli merge failed for %s: %w", c.Name, err)
			}
			res, err := s.SyncDatabase(ctx, dbID)
			if err != nil {
				return fmt.Errorf("push merged vault: %w", err)
			}
			if res.Outcome == OutcomeConflict {
				return errors.New("another concurrent update occurred during resolve; please re-run keesync resolve")
			}
			if err := s.cli.DeleteConflict(ctx, dbID, c.Name); err != nil {
				return fmt.Errorf("delete conflict %s on server: %w", c.Name, err)
			}
			_ = os.Remove(localConflictPath)
			fmt.Printf("Resolved and cleaned up conflict %s.\n", c.Name)
		}
	}
	return nil
}

func (s *Syncer) pullToLocal(ctx context.Context, dbID, localFile string, st *config.State) error {
	data, sha, err := s.cli.DownloadVault(ctx, dbID, "")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(localFile), 0o700); err != nil {
		return err
	}
	if err := atomicWriteFile(localFile, data, 0o600); err != nil {
		return err
	}
	cur := st.Databases[dbID]
	cur.BaseSHA256 = sha
	cur.LastSyncAt = time.Now().UTC()
	st.Databases[dbID] = cur
	return config.SaveState(st)
}

func (s *Syncer) syncPendingConflicts(ctx context.Context, dbID, localFile string) {
	conflicts, err := s.cli.ListConflicts(ctx, dbID)
	if err != nil || len(conflicts) == 0 {
		return
	}
	cDir := s.ConflictsDir(localFile)
	_ = os.MkdirAll(cDir, 0o700)
	for _, c := range conflicts {
		dst := filepath.Join(cDir, c.Name)
		if _, err := os.Stat(dst); err == nil {
			continue
		}
		if data, err := s.cli.DownloadConflict(ctx, dbID, c.Name); err == nil {
			_ = atomicWriteFile(dst, data, 0o600)
		}
	}
}

func readLocalKDBX(path string) ([]byte, string, bool, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, "", false, nil
		}
		return nil, "", false, err
	}
	if len(b) < 12 || !bytes.Equal(b[:4], kdbxMagic) {
		return nil, "", true, fmt.Errorf("local file %s is not a valid KDBX file", path)
	}
	sum := sha256.Sum256(b)
	return b, hex.EncodeToString(sum[:]), true, nil
}

func atomicWriteFile(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".keesync-tmp-*")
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
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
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
