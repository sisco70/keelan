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
			return false, fmt.Errorf("move KeeLan.app to Applications first")
		}
		if isDaemonActive() {
			err := exec.Command("launchctl", "unload", "-w", plist).Run()
			return isDaemonActive(), err
		}
		err := exec.Command("launchctl", "load", "-w", plist).Run()
		return isDaemonActive(), err
	}

	if isDaemonActive() {
		err := exec.Command("systemctl", "--user", "stop", "keelan.service").Run()
		return isDaemonActive(), err
	}
	err := exec.Command("systemctl", "--user", "enable", "--now", "keelan.service").Run()
	return isDaemonActive(), err
}

// ensureMacOSLaunchAgent creates or updates ~/Library/LaunchAgents/net.guarnie.keelan.plist
// pointing to the keelan-daemon binary bundled inside KeeLan.app/Contents/MacOS/.
// Note: macOS APFS is case-insensitive by default, so the daemon binary must NOT be named
// "keelan" alongside the GUI executable "KeeLan" in the same directory.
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
	daemonBin := filepath.Join(filepath.Dir(exe), "keelan-daemon")
	if _, err := os.Stat(daemonBin); err != nil {
		if lp, lerr := exec.LookPath("keelan"); lerr == nil {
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
	plistPath := filepath.Join(agentDir, "net.guarnie.keelan.plist")
	_, existed := os.Stat(plistPath)
	isNew := existed != nil

	content := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>Label</key>
    <string>net.guarnie.keelan</string>
    <key>ProgramArguments</key>
    <array>
        <string>%s</string>
        <string>daemon</string>
        <string>--interval</string>
        <string>15s</string>
    </array>
    <key>RunAtLoad</key>
    <true/>
    <key>ProcessType</key>
    <string>Background</string>
    <key>KeepAlive</key>
    <dict>
        <key>PathState</key>
        <dict>
            <key>%s</key>
            <true/>
        </dict>
    </dict>
    <key>StandardOutPath</key>
    <string>/tmp/keelan.out.log</string>
    <key>StandardErrorPath</key>
    <string>/tmp/keelan.err.log</string>
</dict>
</plist>
`, daemonBin, daemonBin)

	updated := false
	if prev, rerr := os.ReadFile(plistPath); rerr != nil || string(prev) != content {
		if err := os.WriteFile(plistPath, []byte(content), 0o644); err != nil {
			return ""
		}
		updated = !isNew
	}
	if updated && isDaemonActive() {
		_ = exec.Command("launchctl", "unload", plistPath).Run()
		_ = exec.Command("launchctl", "load", "-w", plistPath).Run()
	} else if autoLoad && isNew && !isDaemonActive() {
		_ = exec.Command("launchctl", "load", "-w", plistPath).Run()
	}
	return plistPath
}

// isDaemonActive checks whether the background keelan service is currently running.
func isDaemonActive() bool {
	if goruntime.GOOS == "darwin" {
		return exec.Command("launchctl", "list", "net.guarnie.keelan").Run() == nil
	}
	out, err := exec.Command("systemctl", "--user", "is-active", "keelan.service").Output()
	return err == nil && strings.TrimSpace(string(out)) == "active"
}
