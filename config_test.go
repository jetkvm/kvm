package kvm

import (
	"os"
	"path/filepath"
	"testing"
)

func TestKeyboardMacroStepHoldsOneKeyboardReport(t *testing.T) {
	keys := []string{"KeyA", "KeyB", "KeyC", "KeyD", "KeyE", "KeyF", "KeyG"}
	six := KeyboardMacroStep{Keys: keys[:6], Delay: MinStepDelay}
	if err := six.Validate(); err != nil {
		t.Fatalf("a step with 6 keys was rejected: %v", err)
	}
	seven := KeyboardMacroStep{Keys: keys, Delay: MinStepDelay}
	if err := seven.Validate(); err == nil {
		t.Fatal("a step with 7 keys was accepted, but a keyboard report holds 6")
	}
}

func TestLoadConfigReplacesAnUnknownKeyboardLayout(t *testing.T) {
	previousConfig, previousPath := config, configPath
	t.Cleanup(func() { config, configPath = previousConfig, previousPath })
	for saved, want := range map[string]string{"en_US": "en-US", "": "en-US", "xx-XX": "en-US", "de-DE": "de-DE"} {
		configPath = filepath.Join(t.TempDir(), "kvm_config.json")
		if err := os.WriteFile(configPath, []byte(`{"keyboard_layout":"`+saved+`"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		config = nil
		LoadConfig()
		if config.KeyboardLayout != want {
			t.Errorf("saved layout %q loaded as %q, want %q", saved, config.KeyboardLayout, want)
		}
	}
}
