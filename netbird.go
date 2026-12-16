package kvm

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/jetkvm/kvm/internal/netbird"
)

const netbirdLoginTimeout = 30 * time.Second

var (
	netbirdStatePath = "/userdata/jetkvm/netbird"
	netbirdMu        sync.Mutex
	netbirdNode      *netbird.Node
)

type netbirdLogWriter struct{}

func (netbirdLogWriter) Write(line []byte) (int, error) {
	event := netbirdLogger.Debug()
	if bytes.Contains(line, []byte("level=warn")) || bytes.Contains(line, []byte("level=error")) {
		event = netbirdLogger.Warn()
	}
	event.Msg(string(bytes.TrimSpace(line)))
	return len(line), nil
}

func netbirdLogf(format string, args ...any) {
	netbirdLogger.Warn().Msgf(format, args...)
}

func initNetbird() {
	if !config.NetbirdEnabled {
		return
	}
	netbirdMu.Lock()
	defer netbirdMu.Unlock()
	startNetbirdLocked(nil)
}

func netbirdOptions(managementURL string) netbird.Options {
	hostname := config.NetworkConfig.Hostname.String
	if hostname == "" {
		hostname = GetDefaultHostname()
	}
	return netbird.Options{
		StateDir:      netbirdStatePath,
		Hostname:      hostname,
		ManagementURL: managementURL,
		LogOutput:     netbirdLogWriter{},
		Logf:          netbirdLogf,
		OnChange:      netbirdStatusChanged,
	}
}

func startNetbirdLocked(login *netbird.BrowserLogin) {
	netbirdNode = netbird.StartNode(netbirdOptions(config.NetbirdManagementURL), login)
}

func stopNetbirdLocked() {
	if netbirdNode == nil {
		return
	}
	netbirdNode.Close()
	netbirdNode = nil
	setNetbirdHostNames("")
}

func logoutNetbirdLocked(managementURL string) error {
	stopNetbirdLocked()
	ctx, cancel := context.WithTimeout(context.Background(), netbirdLoginTimeout)
	defer cancel()
	return netbird.Logout(ctx, netbirdOptions(managementURL))
}

func netbirdStatusLocked() netbird.Status {
	if netbirdNode != nil {
		return netbirdNode.Status()
	}
	return netbird.Status{
		HasStoredState: netbird.HasStoredState(netbirdStatePath),
		State:          netbird.StateStopped,
		ManagementURL:  netbird.EffectiveManagementURL(config.NetbirdManagementURL),
	}
}

func netbirdStatusChanged(status netbird.Status) {
	setNetbirdHostNames(status.DNSName)
	broadcastNetbirdStatus(status)
}

func broadcastNetbirdStatus(status netbird.Status) {
	if session := currentSession; session != nil {
		writeJSONRPCEvent("netbirdStatus", status, session)
	}
}

func rpcGetNetbirdStatus() (netbird.Status, error) {
	ensureConfigLoaded()
	netbirdMu.Lock()
	defer netbirdMu.Unlock()
	return netbirdStatusLocked(), nil
}

func rpcSetNetbirdEnabled(enabled bool) error {
	ensureConfigLoaded()
	localAccessMu.Lock()
	defer localAccessMu.Unlock()
	if !enabled {
		if err := keepRemoteWayIn(remoteWayNetbird); err != nil {
			return err
		}
	}
	netbirdMu.Lock()
	defer netbirdMu.Unlock()

	if enabled == config.NetbirdEnabled {
		return nil
	}
	config.NetbirdEnabled = enabled
	if err := SaveConfig(); err != nil {
		config.NetbirdEnabled = !enabled
		return fmt.Errorf("failed to save netbird state: %w", err)
	}
	if enabled {
		startNetbirdLocked(nil)
	} else {
		stopNetbirdLocked()
	}
	broadcastNetbirdStatus(netbirdStatusLocked())
	return nil
}

func rpcLoginNetbird(setupKey string) error {
	ensureConfigLoaded()
	localAccessMu.Lock()
	defer localAccessMu.Unlock()
	if err := keepRemoteWayIn(remoteWayNetbird); err != nil {
		return err
	}
	netbirdMu.Lock()
	defer netbirdMu.Unlock()

	if !config.NetbirdEnabled {
		return errors.New("netbird is not enabled")
	}
	if netbirdStatusLocked().State == netbird.StateConnected {
		return errors.New("log out of netbird first")
	}

	stopNetbirdLocked()
	ctx, cancel := context.WithTimeout(context.Background(), netbirdLoginTimeout)
	defer cancel()

	var login *netbird.BrowserLogin
	var err error
	if setupKey = strings.TrimSpace(setupKey); setupKey != "" {
		err = netbird.Register(ctx, netbirdOptions(config.NetbirdManagementURL), setupKey)
	} else {
		login, err = netbird.BeginBrowserLogin(ctx, config.NetbirdManagementURL)
	}
	startNetbirdLocked(login)
	broadcastNetbirdStatus(netbirdStatusLocked())
	return err
}

func rpcLogoutNetbird() error {
	ensureConfigLoaded()
	localAccessMu.Lock()
	defer localAccessMu.Unlock()
	if err := keepRemoteWayIn(remoteWayNetbird); err != nil {
		return err
	}
	netbirdMu.Lock()
	defer netbirdMu.Unlock()

	if !config.NetbirdEnabled {
		return errors.New("netbird is not enabled")
	}
	if err := logoutNetbirdLocked(config.NetbirdManagementURL); err != nil {
		netbirdLogger.Warn().Err(err).Msg("failed to log out of netbird")
	}
	startNetbirdLocked(nil)
	broadcastNetbirdStatus(netbirdStatusLocked())
	return nil
}

func rpcSetNetbirdManagementURL(managementURL string) error {
	ensureConfigLoaded()
	localAccessMu.Lock()
	defer localAccessMu.Unlock()
	normalized, err := netbird.NormalizeManagementURL(managementURL)
	if err != nil {
		return err
	}
	previous := config.NetbirdManagementURL
	if normalized == previous {
		return nil
	}
	if err := keepRemoteWayIn(remoteWayNetbird); err != nil {
		return err
	}
	netbirdMu.Lock()
	defer netbirdMu.Unlock()

	config.NetbirdManagementURL = normalized
	if err := SaveConfig(); err != nil {
		config.NetbirdManagementURL = previous
		return fmt.Errorf("failed to save the netbird server URL: %w", err)
	}
	if err := logoutNetbirdLocked(previous); err != nil {
		netbirdLogger.Warn().Err(err).Msg("failed to log out of the previous netbird server")
	}
	if config.NetbirdEnabled {
		startNetbirdLocked(nil)
	}
	broadcastNetbirdStatus(netbirdStatusLocked())
	return nil
}
