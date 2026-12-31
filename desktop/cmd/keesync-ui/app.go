package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"keesync/desktop/internal/client"
	"keesync/desktop/internal/config"
	"keesync/desktop/internal/syncer"
)

// version is injected at build time via -ldflags "-X main.version=...".
var version = "0.1.7"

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
	if goruntime.GOOS == "darwin" {
		platform = "macOS"
	}
	return AboutInfo{
		Version:     version,
		Description: "Private, local-network sync for your KeePass vaults across Android, Linux, and macOS — no cloud required.",
		Author:      "Francesco Guarnieri (@sisco70)",
		License:     "Apache License 2.0",
		Client:      fmt.Sprintf("%s · Go · Wails v3", platform),
		Protocol:    "HTTPS v1 · TLS 1.3 · CAS",
		RepoURL:     "https://github.com/sisco70/keesync",
		KofiURL:     "https://ko-fi.com/sisco70",
	}
}

// NewApp constructs a new Wails App service instance.
func NewApp() *App { return &App{ctx: context.Background()} }

func (a *App) setWailsApp(w *application.App) {
	a.wails = w
}

// ServiceStartup is called by Wails v3 when the application initializes.
// On macOS, it auto-registers the bundled LaunchAgent once KeeSync.app is installed.
func (a *App) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	a.ctx = ctx
	if goruntime.GOOS == "darwin" {
		ensureMacOSLaunchAgent(true)
	}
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

// ToggleDaemon starts or stops the background sync daemon via launchd (macOS) or systemd --user (Linux).
func (a *App) ToggleDaemon() (bool, error) {
	if goruntime.GOOS == "darwin" {
		plist := ensureMacOSLaunchAgent(false)
		if plist == "" {
			return false, fmt.Errorf("move KeeSync.app to Applications first")
		}
		if isDaemonActive() {
			err := exec.Command("launchctl", "unload", plist).Run()
			return isDaemonActive(), err
		}
		err := exec.Command("launchctl", "load", "-w", plist).Run()
		return isDaemonActive(), err
	}

	if isDaemonActive() {
		err := exec.Command("systemctl", "--user", "stop", "keesync.service").Run()
		return isDaemonActive(), err
	}
	err := exec.Command("systemctl", "--user", "enable", "--now", "keesync.service").Run()
	return isDaemonActive(), err
}

// ensureMacOSLaunchAgent creates or updates ~/Library/LaunchAgents/net.guarnie.keesync.plist
// pointing to the keesync binary bundled inside KeeSync.app/Contents/MacOS/.
// If autoLoad is true and the plist did not previously exist, it loads the LaunchAgent automatically.
func ensureMacOSLaunchAgent(autoLoad bool) string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	// Avoid registering a LaunchAgent pointing into a read-only mounted .dmg volume.
	if strings.HasPrefix(exe, "/Volumes/") {
		return ""
	}
	daemonBin := filepath.Join(filepath.Dir(exe), "keesync")
	if _, err := os.Stat(daemonBin); err != nil {
		if lp, lerr := exec.LookPath("keesync"); lerr == nil {
			daemonBin = lp
		} else {
			return ""
		}
	}

	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	agentDir := filepath.Join(home, "Library", "LaunchAgents")
	if err := os.MkdirAll(agentDir, 0o755); err != nil {
		return ""
	}
	plistPath := filepath.Join(agentDir, "net.guarnie.keesync.plist")
	_, existed := os.Stat(plistPath)
	isNew := existed != nil

	content := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>Label</key>
    <string>net.guarnie.keesync</string>
    <key>ProgramArguments</key>
    <array>
        <string>%s</string>
        <string>daemon</string>
        <string>--interval</string>
        <string>15s</string>
    </array>
    <key>RunAtLoad</key>
    <true/>
    <key>KeepAlive</key>
    <true/>
    <key>StandardOutPath</key>
    <string>/tmp/keesync.out.log</string>
    <key>StandardErrorPath</key>
    <string>/tmp/keesync.err.log</string>
</dict>
</plist>
`, daemonBin)

	if prev, rerr := os.ReadFile(plistPath); rerr != nil || string(prev) != content {
		if err := os.WriteFile(plistPath, []byte(content), 0o644); err != nil {
			return ""
		}
	}
	if autoLoad && isNew && !isDaemonActive() {
		_ = exec.Command("launchctl", "load", "-w", plistPath).Run()
	}
	return plistPath
}

// isDaemonActive checks whether the background keesync service is currently running.
func isDaemonActive() bool {
	if goruntime.GOOS == "darwin" {
		return exec.Command("launchctl", "list", "net.guarnie.keesync").Run() == nil
	}
	out, err := exec.Command("systemctl", "--user", "is-active", "keesync.service").Output()
	return err == nil && strings.TrimSpace(string(out)) == "active"
}
