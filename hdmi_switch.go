package kvm

import (
	"fmt"
	"sync"
	"time"

	"github.com/jetkvm/kvm/internal/logging"
	"github.com/jetkvm/kvm/internal/tesmart"
)

// HDMI switch extension: control a TESmart HDMI switch over LAN from the web
// UI. The protocol client lives in internal/tesmart; this file wires it into
// the extension lifecycle (config, RPC, polling, state push).
const (
	hdmiSwitchPollInterval = 10 * time.Second
)

var (
	hdmiSwitchLogger = logging.GetSubsystemLogger("hdmi_switch")

	hdmiSwitchMu     sync.Mutex // serializes commands to the switch and state updates
	hdmiSwitchState  tesmart.State
	hdmiSwitchStopCh chan struct{}

	// hdmiSwitchConfigGen is bumped every time config.HdmiSwitch is replaced.
	// It is guarded by configLock and lets a poll discard observations made
	// under a configuration that no longer exists.
	hdmiSwitchConfigGen uint64
)

// hdmiSwitchConfigSnapshot returns a copy of the current configuration together
// with the generation it was read at. Both are read under configLock so a
// concurrent replacement cannot produce a torn view.
func hdmiSwitchConfigSnapshot() (tesmart.Config, uint64) {
	configLock.Lock()
	defer configLock.Unlock()
	gen := hdmiSwitchConfigGen
	if config == nil || config.HdmiSwitch == nil {
		return tesmart.Config{}, gen
	}
	return *config.HdmiSwitch, gen
}

func hdmiSwitchConfigGeneration() uint64 {
	configLock.Lock()
	defer configLock.Unlock()
	return hdmiSwitchConfigGen
}

// commitHdmiSwitchState publishes state only when the configuration it was
// derived from is still current: a poll that raced a settings change must not
// overwrite the state belonging to the new configuration.
func commitHdmiSwitchState(gen uint64, state tesmart.State) bool {
	if hdmiSwitchConfigGeneration() != gen {
		return false
	}
	hdmiSwitchMu.Lock()
	changed := setHdmiSwitchStateLocked(state)
	hdmiSwitchMu.Unlock()
	return changed
}

func getHdmiSwitchState() tesmart.State {
	hdmiSwitchMu.Lock()
	defer hdmiSwitchMu.Unlock()
	return hdmiSwitchState
}

// notifyHdmiSwitchState pushes the current switch state to the active session.
func notifyHdmiSwitchState() {
	state := getHdmiSwitchState()
	writeJSONRPCEvent("hdmiSwitchState", state, currentSession)
}

// setHdmiSwitchStateLocked updates the state and reports whether it changed.
// hdmiSwitchMu must be held.
func setHdmiSwitchStateLocked(state tesmart.State) bool {
	changed := hdmiSwitchState != state
	hdmiSwitchState = state
	return changed
}

// pollHdmiSwitchState reads the active input from the switch once and pushes
// an update if anything changed. It is safe to call when unconfigured.
func pollHdmiSwitchState() {
	cfg, gen := hdmiSwitchConfigSnapshot()
	publish := func(state tesmart.State) {
		if commitHdmiSwitchState(gen, state) {
			notifyHdmiSwitchState()
		}
	}

	if cfg.Host == "" {
		publish(tesmart.State{ActiveInput: -1, Online: false})
		return
	}

	resp, err := tesmart.SendCommand(cfg.Host, cfg.Port, tesmart.CmdReadActive, 0x00)
	if err != nil {
		hdmiSwitchLogger.Warn().Err(err).Msg("failed to poll HDMI switch")
		publish(tesmart.State{ActiveInput: -1, Online: false, PortCount: cfg.PortCount})
		return
	}

	active, err := tesmart.ParseActiveInput(resp)
	if err != nil {
		hdmiSwitchLogger.Warn().Err(err).Str("response", fmt.Sprintf("% x", resp)).Msg("invalid HDMI switch response")
		publish(tesmart.State{ActiveInput: -1, Online: false, PortCount: cfg.PortCount})
		return
	}

	if commitHdmiSwitchState(gen, tesmart.State{ActiveInput: active, Online: true, PortCount: cfg.PortCount}) {
		hdmiSwitchLogger.Info().Int("activeInput", active).Msg("HDMI switch active input changed")
		notifyHdmiSwitchState()
	}
}

func runHdmiSwitchControl(stopCh <-chan struct{}) {
	scopedLogger := hdmiSwitchLogger.With().Str("service", "hdmi_switch").Logger()
	scopedLogger.Info().Msg("Starting HDMI switch control")

	pollHdmiSwitchState()

	ticker := time.NewTicker(hdmiSwitchPollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-stopCh:
			scopedLogger.Info().Msg("Stopping HDMI switch control")
			return
		case <-ticker.C:
			pollHdmiSwitchState()
		}
	}
}

func mountHdmiSwitchControl() error {
	hdmiSwitchMu.Lock()
	defer hdmiSwitchMu.Unlock()
	if hdmiSwitchStopCh != nil {
		return nil // already running
	}
	hdmiSwitchStopCh = make(chan struct{})
	go runHdmiSwitchControl(hdmiSwitchStopCh)
	return nil
}

func unmountHdmiSwitchControl() error {
	hdmiSwitchMu.Lock()
	defer hdmiSwitchMu.Unlock()
	if hdmiSwitchStopCh != nil {
		close(hdmiSwitchStopCh)
		hdmiSwitchStopCh = nil
	}
	return nil
}

// switchHdmiSwitchInput switches to the given 0-based input and refreshes the
// state immediately. The wire command is 1-based, hence the +1.
func switchHdmiSwitchInput(input int) error {
	cfg, _ := hdmiSwitchConfigSnapshot()
	if cfg.Host == "" {
		return fmt.Errorf("HDMI switch is not configured")
	}
	if input < 0 || input >= cfg.PortCount {
		return fmt.Errorf("input %d out of range (0-%d)", input, cfg.PortCount-1)
	}

	resp, err := tesmart.SendCommand(cfg.Host, cfg.Port, tesmart.CmdSwitch, byte(input+1))
	if err != nil {
		return fmt.Errorf("failed to switch HDMI switch input: %w", err)
	}
	// Every command is answered with an active-input frame, so a malformed
	// reply means the command was not understood. The switch applies the
	// change asynchronously, so the reported input may still be the previous
	// one and must not be compared against the requested input.
	if _, err := tesmart.ParseActiveInput(resp); err != nil {
		return fmt.Errorf("invalid response from HDMI switch: %w", err)
	}

	hdmiSwitchLogger.Info().Int("input", input).Msg("Switched HDMI switch input")

	// The switch applies the change asynchronously; give it a moment to
	// settle before reading back, otherwise the poll would report the
	// previous input (kvmd does the same).
	time.Sleep(tesmart.SwitchSettleDelay)
	pollHdmiSwitchState()
	return nil
}

func rpcGetHdmiSwitchState() (tesmart.State, error) {
	return getHdmiSwitchState(), nil
}

func rpcSetHdmiSwitchInput(input int) error {
	return switchHdmiSwitchInput(input)
}

func rpcGetHdmiSwitchConfig() (tesmart.Config, error) {
	cfg, _ := hdmiSwitchConfigSnapshot()
	tesmart.NormalizeConfig(&cfg)
	return cfg, nil
}

func rpcSetHdmiSwitchConfig(newConfig tesmart.Config) (tesmart.Config, error) {
	tesmart.NormalizeConfig(&newConfig)

	LoadConfig()

	// Replace the configuration and publish it to readers atomically, then
	// persist it. Readers take the same lock, so they never observe a
	// half-applied change.
	configLock.Lock()
	previous := config.HdmiSwitch
	config.HdmiSwitch = &newConfig
	hdmiSwitchConfigGen++
	gen := hdmiSwitchConfigGen
	configLock.Unlock()

	if err := SaveConfig(); err != nil {
		// Roll back, but only when nothing newer replaced the configuration in
		// the meantime, so a failed save cannot discard a later update.
		configLock.Lock()
		if hdmiSwitchConfigGen == gen {
			config.HdmiSwitch = previous
			hdmiSwitchConfigGen++
		}
		configLock.Unlock()
		return newConfig, fmt.Errorf("failed to save config: %w", err)
	}

	hdmiSwitchLogger.Info().Str("host", newConfig.Host).Int("port", newConfig.Port).Int("portCount", newConfig.PortCount).Msg("HDMI switch config updated")

	// Refresh immediately so the UI sees the new host/port right away.
	pollHdmiSwitchState()
	return newConfig, nil
}
