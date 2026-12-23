package kvm

import "testing"

func TestConfiguredCaptureMaxDurationDefaultsAndClamps(t *testing.T) {
	defer func() { config = nil }()
	config = &Config{}
	if got := captureManager.EffectiveMaxDuration().Seconds(); got != 60 {
		t.Fatalf("default = %v", got)
	}
	config = &Config{CaptureMaxDurationSec: 100000}
	if got := captureManager.EffectiveMaxDuration().Seconds(); got != 120 {
		t.Fatalf("clamped = %v", got)
	}
}

func TestRpcSetCaptureMaxDurationValidates(t *testing.T) {
	config = &Config{}
	defer func() { config = nil }()
	for _, v := range []int{0, -1, 121, 1 << 30} {
		if err := rpcSetCaptureMaxDuration(v); err == nil {
			t.Errorf("%d accepted", v)
		}
	}
	if config.CaptureMaxDurationSec != 0 {
		t.Fatal("config modified by rejected value")
	}
}
