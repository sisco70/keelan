//go:build windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows/registry"

	"keesync/desktop/internal/config"
)

const (
	winRunKeyPath      = `Software\Microsoft\Windows\CurrentVersion\Run`
	winRunValueName    = "KeeSync"
	winCreateNoWindow  = 0x08000000
	winDaemonExeName   = "keesync-daemon.exe"
)

func winDaemonBinary() string {
	exe, err := os.Executable()
	if err == nil {
		dir := filepath.Dir(exe)
		for _, name := range []string{winDaemonExeName, "keesync.exe"} {
			cand := filepath.Join(dir, name)
			if _, statErr := os.Stat(cand); statErr == nil {
				return cand
			}
		}
	}
	if lp, err := exec.LookPath(winDaemonExeName); err == nil {
		return lp
	}
	if lp, err := exec.LookPath("keesync.exe"); err == nil {
		return lp
	}
	return ""
}

func winPIDPath() string {
	dir, err := config.Dir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "daemon.pid")
}

func setWinAutoStart(daemonBin string, enable bool) {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, winRunKeyPath, registry.SET_VALUE)
	if err != nil {
		return
	}
	defer k.Close()
	if enable {
		cmdLine := fmt.Sprintf(`"%s" daemon --interval 15s`, daemonBin)
		_ = k.SetStringValue(winRunValueName, cmdLine)
	} else {
		_ = k.DeleteValue(winRunValueName)
	}
}

func hasWinAutoStart() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, winRunKeyPath, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	_, _, err = k.GetStringValue(winRunValueName)
	return err == nil
}

// ensureStartupDaemon starts keesync-daemon.exe automatically on first launch if configured for autostart
// (or if this is a fresh install with no disabled marker yet).
func ensureStartupDaemon() {
	if isDaemonActive() {
		return
	}
	if hasWinAutoStart() {
		_, _ = startWindowsDaemon()
	}
}

func startWindowsDaemon() (bool, error) {
	bin := winDaemonBinary()
	if bin == "" {
		return false, fmt.Errorf("%s not found next to keesync-ui.exe", winDaemonExeName)
	}
	cmd := exec.Command(bin, "daemon", "--interval", "15s")
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: winCreateNoWindow,
	}
	if err := cmd.Start(); err != nil {
		return false, err
	}
	if dir, err := config.Dir(); err == nil {
		_ = os.MkdirAll(dir, 0o700)
		_ = os.WriteFile(filepath.Join(dir, "daemon.pid"), []byte(strconv.Itoa(cmd.Process.Pid)), 0o600)
	}
	setWinAutoStart(bin, true)
	time.Sleep(150 * time.Millisecond)
	return isDaemonActive(), nil
}

func stopWindowsDaemon() (bool, error) {
	setWinAutoStart("", false)
	if raw, err := os.ReadFile(winPIDPath()); err == nil {
		if pid, perr := strconv.Atoi(strings.TrimSpace(string(raw))); perr == nil && pid > 0 {
			if p, ferr := os.FindProcess(pid); ferr == nil {
				_ = p.Kill()
			}
		}
		_ = os.Remove(winPIDPath())
	}
	// Also stop any instance launched at Windows login (whose PID wasn't written by this UI session).
	killCmd := exec.Command("taskkill", "/IM", winDaemonExeName, "/F")
	killCmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: winCreateNoWindow,
	}
	_ = killCmd.Run()
	time.Sleep(150 * time.Millisecond)
	return isDaemonActive(), nil
}

func toggleDaemonOS() (bool, error) {
	if isDaemonActive() {
		return stopWindowsDaemon()
	}
	return startWindowsDaemon()
}

func isDaemonActive() bool {
	cmd := exec.Command("tasklist", "/FI", "IMAGENAME eq "+winDaemonExeName, "/NH")
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: winCreateNoWindow,
	}
	out, err := cmd.Output()
	if err != nil {
		return false
	}
	return strings.Contains(strings.ToLower(string(out)), strings.ToLower(winDaemonExeName))
}
