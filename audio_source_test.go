package kvm

import (
	"path/filepath"
	"testing"

	"github.com/jetkvm/kvm/internal/usbgadget"
)

func TestAudioSourceConfigAndEffectiveEnabled(t *testing.T) {
	origConfig := config
	origConfigPath := configPath
	configPath = filepath.Join(t.TempDir(), "kvm_config.json")
	defer func() {
		config = origConfig
		configPath = origConfigPath
	}()

	config = &Config{
		AudioEnabled: true,
		AudioSource:  AudioSourceUSB,
		UsbDevices:   &usbgadget.Devices{Audio: false},
	}

	if effectiveAudioSource() != AudioSourceUSB {
		t.Fatalf("expected usb source, got %s", effectiveAudioSource())
	}
	if effectiveAudioEnabled() {
		t.Fatal("expected usb audio to be disabled when usb_devices.audio is false")
	}

	// Switching to HDMI enables audio even when usb_devices.audio is false
	gain := 6.0
	if err := rpcSetAudioConfig(AudioConfig{
		Enabled: true,
		Source:  AudioSourceHDMI,
		GainDB:  &gain,
	}); err != nil {
		t.Fatalf("rpcSetAudioConfig failed: %v", err)
	}

	if effectiveAudioSource() != AudioSourceHDMI {
		t.Fatalf("expected hdmi source, got %s", effectiveAudioSource())
	}
	if !effectiveAudioEnabled() {
		t.Fatal("expected hdmi audio to be enabled regardless of usb_devices.audio")
	}

	got, err := rpcGetAudioConfig()
	if err != nil {
		t.Fatalf("rpcGetAudioConfig failed: %v", err)
	}
	if !got.Enabled || got.Source != AudioSourceHDMI || got.GainDB == nil || *got.GainDB != 6.0 {
		t.Fatalf("unexpected rpcGetAudioConfig result: %+v", got)
	}

	// Invalid source should return an error
	if err := rpcSetAudioConfig(AudioConfig{Enabled: true, Source: "invalid"}); err == nil {
		t.Fatal("expected error for invalid audio source")
	}
}
