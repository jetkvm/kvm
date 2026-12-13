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

	// hdmiSwitchOpSeq orders observations of the switch. Commands and polls
	// share one TCP endpoint, so an observation that started earlier can finish
	// later; only the most recently started one is allowed to publish.
	hdmiSwitchOpSeq uint64

	// hdmiSwitchConfigUpdateMu serializes configuration changes from install
	// through persistence and rollback, so two concurrent updates cannot strand
	// a configuration whose save failed.
	hdmiSwitchConfigUpdateMu sync.Mutex

	// hdmiSwitchNotifyMu covers building an event and sending it, so events
	// describe the order the state changed in. A notifier therefore always
	// snapshots the current state under the same lock it sends under. It is
	// only ever taken by the notify functions and never while holding
	// hdmiSwitchMu, so the two cannot invert.
	hdmiSwitchNotifyMu sync.Mutex
)

// hdmiSwitchConfigLocked copies the current configuration together with its
// generation. The caller must hold configLock. config is nil before the first
// LoadConfig and tests may reset it, so both levels are checked.
func hdmiSwitchConfigLocked() (tesmart.Config, uint64) {
	gen := hdmiSwitchConfigGen
	if config == nil || config.HdmiSwitch == nil {
		return tesmart.Config{}, gen
	}
	return *config.HdmiSwitch, gen
}

// hdmiSwitchConfigSnapshot returns a copy of the current configuration together
// with the generation it was read at. Both are read under configLock so a
// concurrent replacement cannot produce a torn view.
func hdmiSwitchConfigSnapshot() (tesmart.Config, uint64) {
	configLock.Lock()
	defer configLock.Unlock()
	return hdmiSwitchConfigLocked()
}

func hdmiSwitchConfigGeneration() uint64 {
	configLock.Lock()
	defer configLock.Unlock()
	return hdmiSwitchConfigGen
}

// beginHdmiSwitchObservation snapshots the configuration and claims the next
// position in the observation order in one step. Allocating under configLock
// keeps the pair consistent: an observation can only outrank another one if the
// configuration it read is at least as new, so an obsolete poll that was
// already in flight when a save landed cannot invalidate the refresh that save
// triggered.
func beginHdmiSwitchObservation() (tesmart.Config, uint64, uint64) {
	configLock.Lock()
	defer configLock.Unlock()
	cfg, gen := hdmiSwitchConfigLocked()
	hdmiSwitchMu.Lock()
	hdmiSwitchOpSeq++
	seq := hdmiSwitchOpSeq
	hdmiSwitchMu.Unlock()
	return cfg, gen, seq
}

// commitHdmiSwitchState publishes an observation only when both its
// configuration and its position in the observation order are current: a poll
// that raced a settings change must not overwrite state belonging to the new
// configuration, and an observation that finished after a newer one must not
// replace it with an older reading of the same configuration.
func commitHdmiSwitchState(gen, seq uint64, state tesmart.State) bool {
	if hdmiSwitchConfigGeneration() != gen {
		return false
	}
	hdmiSwitchMu.Lock()
	defer hdmiSwitchMu.Unlock()
	if seq != hdmiSwitchOpSeq {
		return false
	}
	return setHdmiSwitchStateLocked(state)
}

func getHdmiSwitchState() tesmart.State {
	hdmiSwitchMu.Lock()
	defer hdmiSwitchMu.Unlock()
	return hdmiSwitchState
}

// notifyHdmiSwitchState pushes the current switch state to the active session.
func notifyHdmiSwitchState() {
	// Snapshot and send under one lock. Two notifiers run concurrently (the
	// poller and a switch readback): without it, the older one can snapshot
	// offline, be preempted, and send after the newer one sent online, leaving
	// every input disabled until an unrelated change produces another event.
	hdmiSwitchNotifyMu.Lock()
	defer hdmiSwitchNotifyMu.Unlock()

	state := getHdmiSwitchState()
	writeJSONRPCEvent("hdmiSwitchState", state, currentSession)
}

// notifyHdmiSwitchConfig publishes the committed configuration so every open
// panel follows a change made elsewhere: the HTTP API and other browsers can
// replace the switch settings without touching this WebRTC session, and a
// panel left holding the previous host, port count or labels would offer inputs
// the new configuration rejects.
func notifyHdmiSwitchConfig() {
	hdmiSwitchNotifyMu.Lock()
	defer hdmiSwitchNotifyMu.Unlock()

	cfg, _ := hdmiSwitchConfigSnapshot()
	tesmart.NormalizeConfig(&cfg)
	writeJSONRPCEvent("hdmiSwitchConfig", cfg, currentSession)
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
	cfg, gen, seq := beginHdmiSwitchObservation()
	publish := func(state tesmart.State) {
		if commitHdmiSwitchState(gen, seq, state) {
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

	if commitHdmiSwitchState(gen, seq, tesmart.State{ActiveInput: active, Online: true, PortCount: cfg.PortCount}) {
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
	// Take the configuration under the update transaction and release it
	// before dialing. A save installs the new settings before persisting them,
	// so without this a command could be sent to a switch the save is about to
	// reject, while the stored configuration stays on the previous one.
	hdmiSwitchConfigUpdateMu.Lock()
	cfg, _ := hdmiSwitchConfigSnapshot()
	hdmiSwitchConfigUpdateMu.Unlock()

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
	// Wait for an in-flight update to settle. A read that raced a save could
	// otherwise return a configuration that persistence is about to reject,
	// leaving another client's panel showing settings the device rolled back.
	hdmiSwitchConfigUpdateMu.Lock()
	defer hdmiSwitchConfigUpdateMu.Unlock()

	cfg, _ := hdmiSwitchConfigSnapshot()
	tesmart.NormalizeConfig(&cfg)
	return cfg, nil
}

func rpcSetHdmiSwitchConfig(newConfig tesmart.Config) (tesmart.Config, error) {
	// Validate before normalizing: normalization would silently replace an
	// unusable port with the default and report success for a switch the
	// firmware can never reach.
	if err := tesmart.ValidateConfig(newConfig); err != nil {
		return newConfig, err
	}
	tesmart.NormalizeConfig(&newConfig)

	// Serialize the whole transaction: install, persist, roll back. Without
	// this, two concurrent updates can both fail while leaving the second
	// update's rejected configuration installed.
	hdmiSwitchConfigUpdateMu.Lock()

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
		// Roll back so a rejected configuration is never used. The generation
		// check keeps the rollback harmless if the configuration changed by
		// another route meanwhile.
		configLock.Lock()
		if hdmiSwitchConfigGen == gen {
			config.HdmiSwitch = previous
			hdmiSwitchConfigGen++
		}
		configLock.Unlock()

		// Announce the restored configuration while the transaction is still
		// held, so notifications leave in commit order: a snapshot taken after
		// the lock was released could be sent behind a newer commit's one and
		// leave an idle panel showing this rolled-back configuration.
		notifyHdmiSwitchConfig()
		hdmiSwitchConfigUpdateMu.Unlock()
		// The transaction is settled, so a poll may have observed the rejected
		// configuration; refresh the cached state from the restored one.
		pollHdmiSwitchState()
		return newConfig, fmt.Errorf("failed to save config: %w", err)
	}

	// Publish while the transaction is held for the same reason, then release
	// before refreshing so a concurrent read is not held behind the switch
	// round trip.
	notifyHdmiSwitchConfig()
	hdmiSwitchConfigUpdateMu.Unlock()

	hdmiSwitchLogger.Info().Str("host", newConfig.Host).Int("port", newConfig.Port).Int("portCount", newConfig.PortCount).Msg("HDMI switch config updated")

	// Refresh immediately so the UI sees the new host/port right away.
	pollHdmiSwitchState()
	return newConfig, nil
}
