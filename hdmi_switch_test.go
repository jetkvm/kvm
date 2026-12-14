package kvm

import (
	"testing"

	"github.com/jetkvm/kvm/internal/tesmart"
)

// swapHDMISwitchConfig replaces the HDMI switch configuration for the duration
// of a test and restores it afterwards.
func swapHDMISwitchConfig(t *testing.T, cfg *tesmart.Config) {
	t.Helper()

	configLock.Lock()
	var createdConfig bool
	if config == nil {
		config = &Config{}
		createdConfig = true
	}
	previous := config.HdmiSwitch
	config.HdmiSwitch = cfg
	hdmiSwitchConfigGen++
	configLock.Unlock()

	t.Cleanup(func() {
		configLock.Lock()
		config.HdmiSwitch = previous
		hdmiSwitchConfigGen++
		if createdConfig {
			config = nil
		}
		configLock.Unlock()
	})
}

func TestCommitHdmiSwitchStateIgnoresStalePoll(t *testing.T) {
	swapHDMISwitchConfig(t, &tesmart.Config{Host: "127.0.0.1", PortCount: 8})

	hdmiSwitchMu.Lock()
	previous := hdmiSwitchState
	hdmiSwitchMu.Unlock()
	t.Cleanup(func() {
		hdmiSwitchMu.Lock()
		hdmiSwitchState = previous
		hdmiSwitchMu.Unlock()
	})

	// An observation claims its position in the order before it starts reading.
	_, genA, seqA := beginHdmiSwitchObservation()

	// A settings change replaces the configuration while that poll is in flight.
	configLock.Lock()
	hdmiSwitchConfigGen++
	configLock.Unlock()

	if commitHdmiSwitchState(genA, seqA, tesmart.State{ActiveInput: 5, Online: true, PortCount: 8}) {
		t.Fatal("a poll derived from a replaced configuration published state")
	}

	// A new observation under the current configuration, which publishes first.
	_, genB, seqB := beginHdmiSwitchObservation()
	if !commitHdmiSwitchState(genB, seqB, tesmart.State{ActiveInput: 2, Online: true, PortCount: 8}) {
		t.Fatal("a poll derived from the current configuration did not publish state")
	}

	// The older poll now finishes; it must not replace the newer reading even
	// though the configuration is unchanged.
	if commitHdmiSwitchState(genB, seqB-1, tesmart.State{ActiveInput: 1, Online: true, PortCount: 8}) {
		t.Fatal("an observation that started earlier replaced a newer one")
	}
	hdmiSwitchMu.Lock()
	got := hdmiSwitchState
	hdmiSwitchMu.Unlock()
	if got.ActiveInput != 2 || !got.Online {
		t.Fatalf("state = %+v, want active input 2 online", got)
	}
}

func TestRefreshAfterSaveSurvivesObsoletePoll(t *testing.T) {
	swapHDMISwitchConfig(t, &tesmart.Config{Host: "127.0.0.1", PortCount: 8})

	hdmiSwitchMu.Lock()
	previous := hdmiSwitchState
	hdmiSwitchMu.Unlock()
	t.Cleanup(func() {
		hdmiSwitchMu.Lock()
		hdmiSwitchState = previous
		hdmiSwitchMu.Unlock()
	})

	// A poll starts while the switch is unconfigured and blocks before reading.
	_, obsoleteGen, obsoleteSeq := beginHdmiSwitchObservation()

	// A save installs a usable configuration and its refresh reads the switch.
	configLock.Lock()
	config.HdmiSwitch = &tesmart.Config{Host: "127.0.0.1", Port: 5000, PortCount: 8}
	hdmiSwitchConfigGen++
	configLock.Unlock()

	_, refreshGen, refreshSeq := beginHdmiSwitchObservation()
	if obsoleteSeq >= refreshSeq {
		t.Fatalf("obsolete observation seq %d outranked refresh seq %d", obsoleteSeq, refreshSeq)
	}
	if !commitHdmiSwitchState(refreshGen, refreshSeq, tesmart.State{ActiveInput: 3, Online: true, PortCount: 8}) {
		t.Fatal("the refresh after a save did not publish state")
	}

	// The obsolete poll now finishes; it must not discard the refresh either by
	// publishing or by consuming the newest sequence number.
	if commitHdmiSwitchState(obsoleteGen, obsoleteSeq, tesmart.State{ActiveInput: -1, Online: false}) {
		t.Fatal("an obsolete poll published over the post-save refresh")
	}
	hdmiSwitchMu.Lock()
	got := hdmiSwitchState
	hdmiSwitchMu.Unlock()
	if got.ActiveInput != 3 || !got.Online {
		t.Fatalf("state = %+v, want active input 3 online", got)
	}
}

func TestFailedSwitchRestoresHDMISwitchExtension(t *testing.T) {
	ports := useFakeExtensionPort(t)
	swapHDMISwitchConfig(t, nil)

	// The HDMI switch extension is active while holding no serial port.
	if err := extPort.activate("hdmi-switch"); err != nil {
		t.Fatalf("activating the HDMI switch extension: %v", err)
	}
	if !extPort.active("hdmi-switch") {
		t.Fatal("the HDMI switch extension is not active after activation")
	}

	ports.failNextOpens(1)
	if err := extPort.activate("serial-console"); err == nil {
		t.Fatal("the switch reported success although the serial port did not open")
	}
	if !extPort.active("hdmi-switch") {
		t.Fatal("the HDMI switch extension is not active after a failed switch")
	}

	extPort.deactivate()
	if extPort.active("hdmi-switch") {
		t.Fatal("the HDMI switch extension is still active after deactivation")
	}
}

func TestSwitchHdmiSwitchInputRejectsUnconfiguredSwitch(t *testing.T) {
	swapHDMISwitchConfig(t, nil)

	if err := switchHdmiSwitchInput(0); err == nil {
		t.Fatal("an unconfigured HDMI switch accepted an input switch")
	}
}

func TestSwitchHdmiSwitchInputRejectsInputOutOfRange(t *testing.T) {
	// Host is set but the input is rejected before any network I/O happens.
	swapHDMISwitchConfig(t, &tesmart.Config{Host: "127.0.0.1", Port: 5000, PortCount: 4})

	for _, input := range []int{-1, 4, 99} {
		if err := switchHdmiSwitchInput(input); err == nil {
			t.Fatalf("input %d was accepted with a port count of 4", input)
		}
	}
}
