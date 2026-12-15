package kvm

import (
	"fmt"

	"github.com/jetkvm/kvm/internal/sync"
	"github.com/jetkvm/kvm/internal/wireguard"
)

var wireguardManager = wireguard.NewManager(wireguardLogger)

// wireguardSettingsLock makes applying the settings and saving them one step,
// so concurrent requests cannot leave older settings live than the saved ones.
var wireguardSettingsLock sync.Mutex

func defaultWireguardConfig() *wireguard.Config {
	return &wireguard.Config{Addresses: []string{}, Peers: []wireguard.Peer{}}
}

// initWireguard brings the tunnel up at boot when it is enabled. When it is
// disabled, a tunnel the app left behind, for example after the app was
// restarted with a config it could not read, is removed; a tunnel set up by
// hand is left alone (see wireguard.LinkAlias).
func initWireguard() {
	// resolving the endpoints can wait for DNS, so do not hold up the boot
	go func() {
		wireguardSettingsLock.Lock()
		defer wireguardSettingsLock.Unlock()

		// read under the lock, so a save made meanwhile is not overridden
		cfg := *config.WireguardConfig
		if !cfg.Enabled {
			wireguardLogger.Info().Msg("WireGuard is disabled")
			_ = wireguardManager.Apply(cfg)
			return
		}
		if err := cfg.Validate(); err != nil {
			wireguardLogger.Error().Err(err).Msg("invalid WireGuard config, not starting the tunnel")
			wireguardManager.SetError(cfg, err)
			return
		}
		_ = wireguardManager.Apply(cfg)
	}()
}

func storedWireguardConfig() wireguard.Config {
	wireguardSettingsLock.Lock()
	defer wireguardSettingsLock.Unlock()
	return *config.WireguardConfig
}

func rpcGetWireguardSettings() (wireguard.Config, error) {
	return storedWireguardConfig().Masked(), nil
}

func replaceWireguardConfig(next wireguard.Config) error {
	previous := config.WireguardConfig
	if err := wireguardManager.Replace(*previous, next); err != nil {
		return fmt.Errorf("the tunnel could not be updated, so nothing was saved: %w", err)
	}
	config.WireguardConfig = &next
	if err := SaveConfig(); err != nil {
		config.WireguardConfig = previous
		if restoreErr := wireguardManager.Apply(*previous); restoreErr != nil {
			return fmt.Errorf("failed to save config: %w; the previous tunnel could not be restored: %v", err, restoreErr)
		}
		return fmt.Errorf("failed to save config: %w", err)
	}
	return nil
}

func rpcSetWireguardSettings(settings wireguard.Config) error {
	localAccessMu.Lock()
	defer localAccessMu.Unlock()
	if err := keepRemoteWayIn(remoteWayWireguard); err != nil {
		return err
	}
	wireguardSettingsLock.Lock()
	defer wireguardSettingsLock.Unlock()

	if err := settings.Unmask(*config.WireguardConfig); err != nil {
		return err
	}
	if err := settings.Validate(); err != nil {
		return err
	}
	return replaceWireguardConfig(settings)
}

// rpcGenerateWireguardKey replaces the device's private key and returns the
// new public key. The private key never leaves the device.
func rpcGenerateWireguardKey() (string, error) {
	localAccessMu.Lock()
	defer localAccessMu.Unlock()
	if err := keepRemoteWayIn(remoteWayWireguard); err != nil {
		return "", err
	}
	wireguardSettingsLock.Lock()
	defer wireguardSettingsLock.Unlock()

	privateKey, err := wireguard.GeneratePrivateKey()
	if err != nil {
		return "", fmt.Errorf("failed to generate key: %w", err)
	}
	publicKey, err := wireguard.PublicKey(privateKey)
	if err != nil {
		return "", err
	}

	updated := *config.WireguardConfig
	updated.PrivateKey = privateKey
	if err := updated.Validate(); err != nil {
		return "", err
	}
	if err := replaceWireguardConfig(updated); err != nil {
		return "", err
	}
	return publicKey, nil
}

func rpcGetWireguardStatus() (wireguard.Status, error) {
	status := wireguardManager.Status()
	// show the stored key's public key also while the tunnel is off
	status.PublicKey = ""
	if privateKey := storedWireguardConfig().PrivateKey; privateKey != "" {
		status.PublicKey, _ = wireguard.PublicKey(privateKey)
	}
	return status, nil
}

// rpcParseWireguardConfig parses a pasted .conf for the UI to fill in its
// form; nothing is saved.
func rpcParseWireguardConfig(text string) (*wireguard.Config, error) {
	return wireguard.ParseConf(text)
}
