package kvm

import (
	"fmt"

	"github.com/jetkvm/kvm/internal/sync"
	"github.com/jetkvm/kvm/internal/wireguard"
)

var wireguardManager = wireguard.NewManager(wireguardLogger)

// wireguardSettingsLock makes saving the settings and applying them one step,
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

func rpcGetWireguardSettings() (wireguard.Config, error) {
	return config.WireguardConfig.Masked(), nil
}

func rpcSetWireguardSettings(settings wireguard.Config) error {
	wireguardSettingsLock.Lock()
	defer wireguardSettingsLock.Unlock()

	if err := settings.Unmask(*config.WireguardConfig); err != nil {
		return err
	}
	if err := settings.Validate(); err != nil {
		return err
	}

	// Turning WireGuard off removes the tunnel before saving, so a failed
	// removal does not leave the tunnel up while the settings say off.
	if !settings.Enabled {
		if err := wireguardManager.Apply(settings); err != nil {
			return fmt.Errorf("the tunnel could not be removed, so the settings were not saved: %w", err)
		}
	}

	previous := config.WireguardConfig
	config.WireguardConfig = &settings
	if err := SaveConfig(); err != nil {
		config.WireguardConfig = previous
		// the tunnel was removed above, but the saved settings still say on
		if !settings.Enabled && previous.Enabled {
			if restoreErr := wireguardManager.Apply(*previous); restoreErr != nil {
				return fmt.Errorf("failed to save config: %w; restoring the tunnel also failed: %v", err, restoreErr)
			}
		}
		return fmt.Errorf("failed to save config: %w", err)
	}

	if settings.Enabled {
		if err := wireguardManager.Apply(settings); err != nil {
			return fmt.Errorf("settings saved, but the tunnel could not be updated: %w", err)
		}
	}
	return nil
}

// rpcGenerateWireguardKey replaces the device's private key and returns the
// new public key. The private key never leaves the device.
func rpcGenerateWireguardKey() (string, error) {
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

	previous := config.WireguardConfig
	updated := *previous
	updated.PrivateKey = privateKey
	config.WireguardConfig = &updated
	if err := SaveConfig(); err != nil {
		config.WireguardConfig = previous
		return "", fmt.Errorf("failed to save config: %w", err)
	}

	if updated.Enabled {
		// the stored settings can be invalid, for example after an update
		// that validates more strictly
		if err := updated.Validate(); err != nil {
			return "", fmt.Errorf("key saved, but the settings are invalid, so the tunnel was not updated: %w", err)
		}
		if err := wireguardManager.Apply(updated); err != nil {
			return "", fmt.Errorf("key saved, but the tunnel could not be updated: %w", err)
		}
	}
	return publicKey, nil
}

func rpcGetWireguardStatus() (wireguard.Status, error) {
	status := wireguardManager.Status()
	// show the stored key's public key also while the tunnel is off
	status.PublicKey = ""
	if privateKey := config.WireguardConfig.PrivateKey; privateKey != "" {
		status.PublicKey, _ = wireguard.PublicKey(privateKey)
	}
	return status, nil
}

// rpcParseWireguardConfig parses a pasted .conf for the UI to fill in its
// form; nothing is saved.
func rpcParseWireguardConfig(text string) (*wireguard.ImportResult, error) {
	return wireguard.ParseConf(text)
}
