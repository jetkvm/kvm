package kvm

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/jetkvm/kvm/internal/tailscale"
)

var (
	tailscaleStatePath = "/userdata/jetkvm/tailscale"
	tailscaleMu        sync.Mutex
	tailscaleNode      *tailscale.Node
	tailscaleStartErr  error
	tailscaleOpenLink  = func() (*tailscale.Link, error) {
		return tailscale.OpenTUN(tailscaleDebugf)
	}
)

const tailscaleScriptNamesEvery = 30 * time.Second

func initTailscale() {
	go refreshTailscaleScriptNames()
	if !config.TailscaleEnabled {
		return
	}
	go func() {
		tailscaleMu.Lock()
		defer tailscaleMu.Unlock()
		if !config.TailscaleEnabled || tailscaleNode != nil {
			return
		}
		_ = startTailscaleLocked("")
		broadcastTailscaleStatus(tailscaleStatusLocked())
	}()
}

func refreshTailscaleScriptNames() {
	ticker := time.NewTicker(tailscaleScriptNamesEvery)
	defer ticker.Stop()
	for ; ; <-ticker.C {
		readTailscaleNamesWithoutNode()
	}
}

func readTailscaleNamesWithoutNode() {
	tailscaleMu.Lock()
	defer tailscaleMu.Unlock()
	if tailscaleNode == nil {
		setTailscaleHostNames(tailscaleStatusLocked())
	}
}

func tailscaleStatusChanged(status *tailscale.Status) {
	setTailscaleHostNames(status)
	broadcastTailscaleStatus(status)
}

func startTailscaleLocked(authKey string) error {
	if tailscale.CheckInstalled() {
		tailscaleLogger.Warn().Msg("turning the built-in tailscale client off beside the installation in /userdata/tailscale")
		config.TailscaleEnabled = false
		tailscaleStartErr = nil
		if err := SaveConfig(); err != nil {
			tailscaleLogger.Warn().Err(err).Msg("failed to save tailscale state")
		}
		return errors.New("switch the Tailscale installation in /userdata/tailscale to the built-in client before you enable it")
	}

	tailscaleNode, tailscaleStartErr = tailscale.StartNode(tailscale.NodeOptions{
		StateDir:   tailscaleStatePath,
		Hostname:   tailscaleHostname(),
		ControlURL: config.TailscaleControlURL,
		AuthKey:    authKey,
		ExitNode:   config.TailscaleExitNode,
		OpenLink:   tailscaleOpenLink,
		Logf:       tailscaleLogf,
		Errorf:     tailscaleErrorf,
		Debugf:     tailscaleDebugf,
		OnChange:   tailscaleStatusChanged,
	})
	if tailscaleStartErr != nil {
		tailscaleNode = nil
		tailscaleLogger.Error().Err(tailscaleStartErr).Msg("failed to start tailscale")
	}
	return tailscaleStartErr
}

func stopTailscaleLocked() {
	if tailscaleNode == nil {
		return
	}
	if err := tailscaleNode.Close(); err != nil {
		tailscaleLogger.Warn().Err(err).Msg("failed to stop tailscale")
	}
	tailscaleNode = nil
	setTailscaleHostNames(nil)
}

func logoutTailscaleLocked(controlURL string) error {
	if node := tailscaleNode; node != nil {
		tailscaleNode = nil
		err := node.Logout()
		setTailscaleHostNames(nil)
		return err
	}
	if tailscale.CheckInstalled() {
		return nil
	}
	return tailscale.LogoutStored(tailscale.NodeOptions{
		StateDir:   tailscaleStatePath,
		Hostname:   tailscaleHostname(),
		ControlURL: controlURL,
		Logf:       tailscaleLogf,
		Errorf:     tailscaleErrorf,
		Debugf:     tailscaleDebugf,
	})
}

func restartTailscaleForHostname() {
	tailscaleMu.Lock()
	defer tailscaleMu.Unlock()

	if tailscaleNode == nil {
		return
	}

	tailscaleLogger.Info().Str("hostname", tailscaleHostname()).Msg("restarting tailscale with the new hostname")
	stopTailscaleLocked()
	_ = startTailscaleLocked("")
	broadcastTailscaleStatus(tailscaleStatusLocked())
}

func tailscaleHostname() string {
	if hostname := config.NetworkConfig.Hostname.String; hostname != "" {
		return hostname
	}
	return GetDefaultHostname()
}

func tailscaleLogf(format string, args ...any) {
	tailscaleLogger.Info().Msg(strings.TrimSpace(fmt.Sprintf(format, args...)))
}

func tailscaleErrorf(format string, args ...any) {
	tailscaleLogger.Error().Msg(strings.TrimSpace(fmt.Sprintf(format, args...)))
}

func tailscaleDebugf(format string, args ...any) {
	if e := tailscaleLogger.Debug(); e.Enabled() {
		e.Msg(strings.TrimSpace(fmt.Sprintf(format, args...)))
	}
}

func broadcastTailscaleStatus(status *tailscale.Status) {
	tailscaleCert.setDomain(tailscaleCertDomain(status))
	if session := currentSession; session != nil {
		writeJSONRPCEvent("tailscaleStatus", status, session)
	}
}

func tailscaleStatusLocked() *tailscale.Status {
	if tailscaleNode != nil {
		return tailscaleNode.Status()
	}

	external, _ := tailscale.GetStatus(config.TailscaleControlURL, func(err error) {
		tailscaleLogger.Warn().Err(err).Msg("failed to get tailscale status")
	})
	if external != nil && external.Installed {
		return external
	}

	status := &tailscale.Status{
		HasStoredState: tailscale.HasStoredState(tailscaleStatePath),
		Installed:      true,
		Builtin:        true,
		Enabled:        config.TailscaleEnabled,
		ControlURL:     tailscale.EffectiveControlURL(config.TailscaleControlURL),
	}
	if tailscaleStartErr != nil {
		status.Error = tailscaleStartErr.Error()
	}
	return status
}

func rpcGetTailscaleStatus() (*tailscale.Status, error) {
	ensureConfigLoaded()
	tailscaleMu.Lock()
	defer tailscaleMu.Unlock()
	return tailscaleStatusLocked(), nil
}

func rpcSetTailscaleEnabled(enabled bool) error {
	ensureConfigLoaded()
	localAccessMu.Lock()
	defer localAccessMu.Unlock()
	if !enabled {
		if err := keepRemoteWayIn(remoteWayTailscale); err != nil {
			return err
		}
	}
	tailscaleMu.Lock()
	defer tailscaleMu.Unlock()

	if enabled == config.TailscaleEnabled {
		return nil
	}
	config.TailscaleEnabled = enabled
	if err := SaveConfig(); err != nil {
		config.TailscaleEnabled = !enabled
		return fmt.Errorf("failed to save tailscale state: %w", err)
	}

	var err error
	if enabled {
		if err = startTailscaleLocked(""); err != nil {
			config.TailscaleEnabled = false
			if saveErr := SaveConfig(); saveErr != nil {
				tailscaleLogger.Warn().Err(saveErr).Msg("failed to save tailscale state")
			}
		}
	} else {
		stopTailscaleLocked()
	}

	if !config.TailscaleEnabled {
		tailscaleStartErr = nil
	}

	broadcastTailscaleStatus(tailscaleStatusLocked())
	return err
}

func rpcSetTailscaleExitNode(enabled bool) error {
	ensureConfigLoaded()
	tailscaleMu.Lock()
	defer tailscaleMu.Unlock()

	if tailscaleNode == nil {
		return errTailscaleNotRunning
	}
	if err := tailscaleNode.SetExitNode(enabled); err != nil {
		broadcastTailscaleStatus(tailscaleStatusLocked())
		return fmt.Errorf("failed to set the exit node: %w", err)
	}

	config.TailscaleExitNode = enabled
	err := SaveConfig()
	broadcastTailscaleStatus(tailscaleStatusLocked())
	if err != nil {
		return fmt.Errorf("failed to save tailscale state: %w", err)
	}
	return nil
}

func rpcLoginTailscale(authKey string) error {
	ensureConfigLoaded()
	localAccessMu.Lock()
	defer localAccessMu.Unlock()
	if err := keepRemoteWayIn(remoteWayTailscale); err != nil {
		return err
	}
	tailscaleMu.Lock()
	defer tailscaleMu.Unlock()

	if !config.TailscaleEnabled {
		return errors.New("tailscale is not enabled")
	}

	stopTailscaleLocked()
	err := startTailscaleLocked(strings.TrimSpace(authKey))
	broadcastTailscaleStatus(tailscaleStatusLocked())
	return err
}

func rpcLogoutTailscale() error {
	ensureConfigLoaded()
	localAccessMu.Lock()
	defer localAccessMu.Unlock()
	if err := keepRemoteWayIn(remoteWayTailscale); err != nil {
		return err
	}
	tailscaleMu.Lock()
	defer tailscaleMu.Unlock()

	if tailscaleNode == nil {
		return errTailscaleNotRunning
	}

	if err := logoutTailscaleLocked(config.TailscaleControlURL); err != nil {
		tailscaleLogger.Warn().Err(err).Msg("failed to log out of tailscale")
	}
	err := startTailscaleLocked("")
	broadcastTailscaleStatus(tailscaleStatusLocked())
	return err
}

func rpcSwitchTailscaleToBuiltin() error {
	ensureConfigLoaded()
	tailscaleMu.Lock()
	defer tailscaleMu.Unlock()

	script := tailscale.DefaultScriptInstall
	if !script.Installed() {
		return errors.New("no Tailscale installation in /userdata/tailscale")
	}
	controlURL, err := script.ControlURL()
	if err != nil {
		return fmt.Errorf("failed to read the Tailscale installation: %w", err)
	}

	previousURL, previousEnabled := config.TailscaleControlURL, config.TailscaleEnabled
	revertConfig := func() {
		config.TailscaleControlURL, config.TailscaleEnabled = previousURL, previousEnabled
		if err := SaveConfig(); err != nil {
			tailscaleLogger.Warn().Err(err).Msg("failed to save tailscale state")
		}
	}
	config.TailscaleControlURL = controlURL
	config.TailscaleEnabled = true
	if err := SaveConfig(); err != nil {
		config.TailscaleControlURL, config.TailscaleEnabled = previousURL, previousEnabled
		return fmt.Errorf("failed to save tailscale state: %w", err)
	}

	stopTailscaleLocked()
	if err := script.SwitchToBuiltin(tailscaleStatePath); err != nil {
		revertConfig()
		return fmt.Errorf("failed to switch to the built-in client: %w", err)
	}

	if err := startTailscaleLocked(""); err != nil {
		revertConfig()
		tailscaleStartErr = nil
		err = errors.Join(err, script.Restore())
		broadcastTailscaleStatus(tailscaleStatusLocked())
		return fmt.Errorf("failed to start the built-in client: %w", err)
	}
	if err := script.RemoveLeftovers(); err != nil {
		tailscaleLogger.Warn().Err(err).Msg("failed to remove the rest of the tailscale script installation")
	}
	broadcastTailscaleStatus(tailscaleStatusLocked())
	return nil
}

func rpcSetTailscaleControlURL(controlURL string) error {
	ensureConfigLoaded()
	localAccessMu.Lock()
	defer localAccessMu.Unlock()
	requested, err := tailscale.NormalizeControlURL(controlURL)
	if err != nil {
		return err
	}
	if tailscale.EffectiveControlURL(requested) != tailscale.EffectiveControlURL(config.TailscaleControlURL) {
		if err := keepRemoteWayIn(remoteWayTailscale); err != nil {
			return err
		}
	}
	tailscaleMu.Lock()
	defer tailscaleMu.Unlock()

	previousURL := config.TailscaleControlURL

	normalized, err := tailscale.SetControlURL(controlURL)
	if err != nil {
		return err
	}

	config.TailscaleControlURL = normalized
	if err := SaveConfig(); err != nil {
		config.TailscaleControlURL = previousURL
		return fmt.Errorf("failed to save tailscale control URL: %w", err)
	}

	if tailscale.EffectiveControlURL(normalized) == tailscale.EffectiveControlURL(previousURL) {
		return nil
	}
	if tailscaleNode == nil {
		if err := logoutTailscaleLocked(previousURL); err != nil {
			config.TailscaleControlURL = previousURL
			if saveErr := SaveConfig(); saveErr != nil {
				tailscaleLogger.Warn().Err(saveErr).Msg("failed to save tailscale control URL")
			}
			return fmt.Errorf("failed to log out of the previous control server: %w", err)
		}
		return nil
	}

	if err := logoutTailscaleLocked(previousURL); err != nil {
		tailscaleLogger.Warn().Err(err).Msg("failed to log out of tailscale")
	}
	err = startTailscaleLocked("")
	broadcastTailscaleStatus(tailscaleStatusLocked())
	return err
}
