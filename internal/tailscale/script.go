package tailscale

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"tailscale.com/ipn"
	"tailscale.com/ipn/store"
	"tailscale.com/types/logger"
)

type ScriptInstall struct {
	Dir         string
	InitScripts []string
	CLILink     string
}

var DefaultScriptInstall = ScriptInstall{
	Dir:         "/userdata/tailscale",
	InitScripts: []string{"/userdata/init.d/S22tailscale", "/etc/init.d/S22tailscale"},
	CLILink:     "/bin/tailscale",
}

var (
	scriptStopTimeout = 10 * time.Second
	scriptKillTimeout = 5 * time.Second
)

func (s ScriptInstall) binary() string     { return filepath.Join(s.Dir, "tailscale") }
func (s ScriptInstall) daemon() string     { return filepath.Join(s.Dir, "tailscaled") }
func (s ScriptInstall) removedDir() string { return s.Dir + ".removed" }
func (s ScriptInstall) stateFile() string {
	return filepath.Join(s.Dir, "var", "tailscaled.state")
}

func (s ScriptInstall) Installed() bool {
	_, err := os.Stat(s.binary())
	return err == nil
}

func (s ScriptInstall) ControlURL() (string, error) {
	st, err := store.New(logger.Discard, s.stateFile())
	if err != nil {
		return "", err
	}
	current, err := st.ReadState(ipn.CurrentProfileStateKey)
	if errors.Is(err, ipn.ErrStateNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read current profile: %w", err)
	}
	raw, err := st.ReadState(ipn.StateKey(current))
	if err != nil {
		return "", fmt.Errorf("read profile %s: %w", current, err)
	}
	var prefs ipn.Prefs
	if err := json.Unmarshal(raw, &prefs); err != nil {
		return "", fmt.Errorf("parse profile %s: %w", current, err)
	}
	if prefs.ControlURL == DefaultControlURL {
		return "", nil
	}
	return prefs.ControlURL, nil
}

func (s ScriptInstall) SwitchToBuiltin(stateDir string) error {
	if err := os.RemoveAll(s.removedDir()); err != nil {
		return err
	}
	if err := s.stopDaemon(); err != nil {
		return err
	}
	if err := os.Rename(s.Dir, s.removedDir()); err != nil {
		return errors.Join(err, s.startDaemon())
	}
	movedState := filepath.Join(s.removedDir(), "var", "tailscaled.state")
	if err := copyState(movedState, filepath.Join(stateDir, "tailscaled.state")); err != nil {
		return errors.Join(err, s.Restore())
	}
	return nil
}

func (s ScriptInstall) Restore() error {
	if err := os.Rename(s.removedDir(), s.Dir); err != nil {
		return err
	}
	return s.startDaemon()
}

func (s ScriptInstall) RemoveLeftovers() error {
	var errs []error
	for _, path := range append(slices.Clone(s.InitScripts), s.CLILink) {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	errs = append(errs, os.RemoveAll(s.removedDir()))
	return errors.Join(errs...)
}

func (s ScriptInstall) daemonPIDs() []int {
	paths := []string{s.daemon()}
	if resolved, err := filepath.EvalSymlinks(s.daemon()); err == nil {
		paths = append(paths, resolved)
	}
	entries, _ := os.ReadDir("/proc")
	var pids []int
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		exe, err := os.Readlink(filepath.Join("/proc", entry.Name(), "exe"))
		if err == nil && slices.Contains(paths, strings.TrimSuffix(exe, " (deleted)")) {
			pids = append(pids, pid)
		}
	}
	return pids
}

func (s ScriptInstall) stopDaemon() error {
	if s.signalDaemon(syscall.SIGTERM, scriptStopTimeout) || s.signalDaemon(syscall.SIGKILL, scriptKillTimeout) {
		return nil
	}
	return errors.New("the tailscaled of the script installation did not stop")
}

func (s ScriptInstall) signalDaemon(sig syscall.Signal, timeout time.Duration) bool {
	for _, pid := range s.daemonPIDs() {
		_ = syscall.Kill(pid, sig)
	}
	deadline := time.Now().Add(timeout)
	for len(s.daemonPIDs()) > 0 {
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(100 * time.Millisecond)
	}
	return true
}

func (s ScriptInstall) startDaemon() error {
	cmd := exec.Command(s.daemon())
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

func copyState(src, dst string) error {
	data, err := os.ReadFile(src)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	tmp := dst + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		return errors.Join(err, f.Close())
	}
	if err := errors.Join(f.Sync(), f.Close()); err != nil {
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(dst))
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}
