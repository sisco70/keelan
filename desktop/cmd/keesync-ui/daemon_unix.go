//go:build !windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"
)

func ensureStartupDaemon() {
	if goruntime.GOOS == "darwin" {
		ensureMacOSLaunchAgent(true)
	}
}

func toggleDaemonOS() (bool, error) {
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
    <dict>
        <key>PathState</key>
        <dict>
            <key>%s</key>
            <true/>
        </dict>
    </dict>
    <key>StandardOutPath</key>
    <string>/tmp/keesync.out.log</string>
    <key>StandardErrorPath</key>
    <string>/tmp/keesync.err.log</string>
</dict>
</plist>
`, daemonBin, daemonBin)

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
