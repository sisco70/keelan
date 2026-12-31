package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"keelan/desktop/internal/client"
	"keelan/desktop/internal/config"
	"keelan/desktop/internal/syncer"
)

// version is injected at build time via -ldflags "-X main.version=...".
var version = "0.4.0"

// App exposes desktop UI actions (pairing, sync, import/export, daemon control, logs) to the Wails v3 frontend.
type App struct {
	ctx   context.Context
	wails *application.App
}

type AboutInfo struct {
	Version     string `json:"version"`
	Description string `json:"description"`
	Author      string `json:"author"`
	License     string `json:"license"`
	Client      string `json:"client"`
	Protocol    string `json:"protocol"`
	RepoURL     string `json:"repoUrl"`
	KofiURL     string `json:"kofiUrl"`
}

// GetAbout returns version, author, and general metadata for the About dialog.
func (a *App) GetAbout() AboutInfo {
	platform := "Linux"
	switch goruntime.GOOS {
	case "darwin":
		platform = "macOS"
	case "windows":
		platform = "Windows"
	}
	return AboutInfo{
		Version:     version,
		Description: "Private, local-network sync for your KeePass vaults across Android, Linux, macOS, and Windows — no cloud required.",
		Author:      "Francesco Guarnieri (@sisco70)",
		License:     "Apache License 2.0",
		Client:      fmt.Sprintf("%s · Go · Wails v3", platform),
		Protocol:    "HTTPS v1 · TLS 1.3 · CAS",
		RepoURL:     "https://github.com/sisco70/keelan",
		KofiURL:     "https://ko-fi.com/sisco70",
	}
}

// NewApp constructs a new Wails App service instance.
func NewApp() *App { return &App{ctx: context.Background()} }

func (a *App) setWailsApp(w *application.App) {
	a.wails = w
}

// ServiceStartup is called by Wails v3 when the application initializes.
// On macOS/Windows, it ensures the background sync daemon is registered/started.
func (a *App) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	a.ctx = ctx
	ensureStartupDaemon()
	return nil
}

type DBView struct {
	ID           string `json:"id"`
	LocalFile    string `json:"localFile"`
	SizeLabel    string `json:"sizeLabel"`
	HashShort    string `json:"hashShort"`
	LastSync     string `json:"lastSync"`
	Exists       bool   `json:"exists"`
	PendingPush  bool   `json:"pendingPush"`
	ConflictName string `json:"conflictName"`
}

type StatusView struct {
	Paired       bool     `json:"paired"`
	Host         string   `json:"host"`
	DeviceName   string   `json:"deviceName"`
	DefaultDir   string   `json:"defaultDir"`
	Reachable    bool     `json:"reachable"`
	DaemonActive bool     `json:"daemonActive"`
	User         string   `json:"user"`
	Databases    []DBView `json:"databases"`
}

type ProbeView struct {
	NormalizedHost string `json:"normalizedHost"`
	Fingerprint    string `json:"fingerprint"`
	VerifyCode     string `json:"verifyCode"`
}

// GetStatus returns the current pairing status, server reachability, daemon state, and per-database metadata.
func (a *App) GetStatus() StatusView {
	cfg, err := config.LoadConfig()
	if err != nil {
		home, _ := os.UserHomeDir()
		hostName, _ := os.Hostname()
		return StatusView{
			Paired:       false,
			DeviceName:   hostName,
			DefaultDir:   filepath.Join(home, "KeePass"),
			DaemonActive: isDaemonActive(),
		}
	}

	st, _ := config.LoadState()
	s := syncer.New(cfg)
	reachable := s.CheckReachable(a.ctx)

	var currentUser string
	if reachable {
		cli := client.New(cfg.Host, cfg.Fingerprint, cfg.Token, 3*time.Second)
		if me, merr := cli.Me(a.ctx); merr == nil {
			currentUser = me.User
		}
	}

	dbs := make([]DBView, 0, len(cfg.Databases))
	for _, id := range cfg.SortedDatabaseIDs() {
		p := cfg.Databases[id]
		dbSt := st.Databases[id]
		v := DBView{
			ID:           id,
			LocalFile:    p,
			SizeLabel:    "Not downloaded",
			ConflictName: dbSt.LastConflictName,
		}
		if dbSt.BaseSHA256 != "" && len(dbSt.BaseSHA256) >= 8 {
			v.HashShort = dbSt.BaseSHA256[:8]
		}
		if !dbSt.LastSyncAt.IsZero() {
			v.LastSync = dbSt.LastSyncAt.Local().Format("2006-01-02 15:04")
		}
		if b, rerr := os.ReadFile(p); rerr == nil {
			v.Exists = true
			v.SizeLabel = fmt.Sprintf("%d KB", (len(b)+1023)/1024)
			sum := sha256.Sum256(b)
			lh := hex.EncodeToString(sum[:])
			if dbSt.BaseSHA256 != "" && lh != dbSt.BaseSHA256 {
				v.PendingPush = true
			}
		}
		dbs = append(dbs, v)
	}

	return StatusView{
		Paired:       true,
		Host:         cfg.Host,
		DeviceName:   cfg.DeviceName,
		DefaultDir:   cfg.EffectiveDefaultDir(),
		Reachable:    reachable,
		DaemonActive: isDaemonActive(),
		User:         currentUser,
		Databases:    dbs,
	}
}

func (a *App) ChooseFolder() (string, error) {
	return a.wails.Dialog.OpenFile().
		SetTitle("Choose local KeePass folder").
		CanChooseDirectories(true).
		CanChooseFiles(false).
		PromptForSingleSelection()
}

func (a *App) ProbeServer(rawHost string) (ProbeView, error) {
	norm := config.NormalizeHost(rawHost)
	if norm == "" {
		return ProbeView{}, fmt.Errorf("server host is required")
	}
	fp, err := client.ProbeServerFingerprint(norm, 3*time.Second)
	if err != nil {
		return ProbeView{}, err
	}
	code := strings.ToUpper(fp[:4] + "-" + fp[4:8])
	return ProbeView{
		NormalizedHost: norm,
		Fingerprint:    fp,
		VerifyCode:     code,
	}, nil
}

func (a *App) RegisterUser(normalizedHost, fingerprint, username, folder, deviceName string) error {
	ex, err := client.Register(a.ctx, normalizedHost, fingerprint, username)
	if err != nil {
		config.AppendLog("ERR", "register", err.Error())
		return err
	}
	return a.finishPairing(normalizedHost, fingerprint, ex.Token, ex.Subnet, folder, deviceName)
}

func (a *App) PairWithPIN(normalizedHost, fingerprint, pin, folder, deviceName string) error {
	ex, err := client.ExchangePIN(a.ctx, normalizedHost, fingerprint, pin)
	if err != nil {
		config.AppendLog("ERR", "pair", err.Error())
		return err
	}
	return a.finishPairing(normalizedHost, fingerprint, ex.Token, ex.Subnet, folder, deviceName)
}

func (a *App) PairWithURI(rawURI, folder, deviceName string) error {
	info, err := config.ParsePairingURI(rawURI)
	if err != nil {
		return err
	}
	return a.finishPairing(info.Host, info.Fingerprint, info.Token, info.Subnet, folder, deviceName)
}

func (a *App) finishPairing(host, fp, token, subnet, folder, deviceName string) error {
	if strings.TrimSpace(folder) == "" {
		home, _ := os.UserHomeDir()
		folder = filepath.Join(home, "KeePass")
	}
	absDir, err := filepath.Abs(folder)
	if err != nil {
		return err
	}
	if strings.TrimSpace(deviceName) == "" {
		deviceName, _ = os.Hostname()
	}

	cfg := &config.Config{
		Host:        host,
		Fingerprint: fp,
		Token:       token,
		Subnet:      subnet,
		DefaultDir:  absDir,
		Databases:   map[string]string{},
		DeviceName:  deviceName,
	}

	s := syncer.New(cfg)
	if !s.CheckReachable(a.ctx) {
		return fmt.Errorf("server %s is not reachable", host)
	}

	// Auto-discover existing databases for this user; default to "main" if server is empty.
	if remoteDBs, err := s.DiscoverServerDatabases(a.ctx); err == nil && len(remoteDBs) > 0 {
		for _, id := range remoteDBs {
			cfg.Databases[id] = filepath.Join(absDir, id+".kdbx")
		}
	} else {
		cfg.Databases["main"] = filepath.Join(absDir, "main.kdbx")
	}

	if err := config.SaveConfig(cfg); err != nil {
		return err
	}
	config.AppendLog("INFO", "pair", "Paired with "+cfg.Host)
	_, err = syncer.New(cfg).SyncAll(a.ctx)
	return err
}

func (a *App) Unpair() error {
	config.AppendLog("INFO", "pair", "Unpaired server")
	return config.ClearConfig()
}

func (a *App) ForceSyncAll() (string, error) {
	cfg, err := config.LoadConfig()
	if err != nil {
		return "", err
	}
	results, err := syncer.New(cfg).SyncAll(a.ctx)
	if err != nil {
		return "", err
	}
	for _, r := range results {
		if r.Outcome == syncer.OutcomeConflict {
			return fmt.Sprintf("Conflict on %s: %s", r.DatabaseID, r.ConflictFile), nil
		}
		if r.Outcome == syncer.OutcomeOffline {
			return "Server unreachable", nil
		}
	}
	return "Synced", nil
}

func (a *App) ForceSyncOne(dbID string) (string, error) {
	cfg, err := config.LoadConfig()
	if err != nil {
		return "", err
	}
	s := syncer.New(cfg)
	if !s.CheckReachable(a.ctx) {
		return "Server unreachable", nil
	}
	res, err := s.SyncDatabase(a.ctx, dbID)
	if err != nil {
		return "", err
	}
	if res.Outcome == syncer.OutcomeConflict {
		return fmt.Sprintf("Conflict saved: %s", res.ConflictFile), nil
	}
	return string(res.Outcome), nil
}

func (a *App) DiscoverDatabases() ([]string, error) {
	cfg, err := config.LoadConfig()
	if err != nil {
		return nil, err
	}
	all, err := syncer.New(cfg).DiscoverServerDatabases(a.ctx)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(all))
	for _, id := range all {
		if _, exists := cfg.Databases[id]; !exists {
			out = append(out, id)
		}
	}
	return out, nil
}

func (a *App) AddDatabases(ids []string) error {
	cfg, err := config.LoadConfig()
	if err != nil {
		return err
	}
	baseDir := cfg.EffectiveDefaultDir()
	for _, id := range ids {
		if _, exists := cfg.Databases[id]; !exists {
			cfg.Databases[id] = filepath.Join(baseDir, id+".kdbx")
		}
	}
	if err := config.SaveConfig(cfg); err != nil {
		return err
	}
	s := syncer.New(cfg)
	for _, id := range ids {
		if _, err := s.SyncDatabase(a.ctx, id); err != nil {
			config.AppendLog("ERR", id, err.Error())
		}
	}
	return nil
}

func (a *App) RemoveDatabase(dbID string) error {
	cfg, err := config.LoadConfig()
	if err != nil {
		return err
	}
	delete(cfg.Databases, dbID)
	if err := config.SaveConfig(cfg); err != nil {
		return err
	}
	config.AppendLog("INFO", dbID, "Removed database from local sync")
	return nil
}

func (a *App) ImportDatabase(dbID string) (string, error) {
	cfg, err := config.LoadConfig()
	if err != nil {
		return "", err
	}
	src, err := a.wails.Dialog.OpenFile().
		SetTitle("Import from .kdbx").
		AddFilter("KeePass Database (*.kdbx)", "*.kdbx").
		AddFilter("All Files (*.*)", "*").
		PromptForSingleSelection()
	if err != nil || src == "" {
		return "", err
	}
	res, err := syncer.New(cfg).ImportFromFile(a.ctx, dbID, src)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Imported %s.kdbx (%s)", dbID, res.Outcome), nil
}

func (a *App) ExportDatabase(dbID string) (string, error) {
	cfg, err := config.LoadConfig()
	if err != nil {
		return "", err
	}
	dst, err := a.wails.Dialog.SaveFile().
		SetMessage("Export to .kdbx").
		SetFilename(dbID + "-backup.kdbx").
		AddFilter("KeePass Database (*.kdbx)", "*.kdbx").
		PromptForSingleSelection()
	if err != nil || dst == "" {
		return "", err
	}
	if err := syncer.New(cfg).ExportToFile(dbID, dst); err != nil {
		return "", err
	}
	return fmt.Sprintf("Exported %s.kdbx", dbID), nil
}

func (a *App) GetLogs() []string {
	lines := config.ReadLogs()
	// Reverse to show newest first (same as Android)
	for i, j := 0, len(lines)-1; i < j; i, j = i+1, j-1 {
		lines[i], lines[j] = lines[j], lines[i]
	}
	return lines
}

func (a *App) ClearLogs() {
	config.ClearLogs()
}

// OpenURL opens a trusted HTTPS link in the operating system's default browser.
func (a *App) OpenURL(rawURL string) {
	if strings.HasPrefix(rawURL, "https://") {
		_ = a.wails.Browser.OpenURL(rawURL)
	}
}

// ToggleDaemon starts or stops the background sync daemon via launchd (macOS),
// systemd --user (Linux), or background process + HKCU Run key (Windows).
func (a *App) ToggleDaemon() (bool, error) {
	return toggleDaemonOS()
}

// PairSelf issues a fresh 5-minute PIN and QR code for pairing another device for the current user.
func (a *App) PairSelf() (client.PairInfo, error) {
	cfg, err := config.LoadConfig()
	if err != nil {
		return client.PairInfo{}, err
	}
	cli := client.New(cfg.Host, cfg.Fingerprint, cfg.Token, 8*time.Second)
	return cli.PairSelf(a.ctx)
}
