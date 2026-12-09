package kvm

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSetKeyboardMacrosLimitsChangedStepsToOneKeyboardReport(t *testing.T) {
	previousConfig, previousPath := config, configPath
	t.Cleanup(func() { config, configPath = previousConfig, previousPath })
	configPath = filepath.Join(t.TempDir(), "kvm_config.json")

	seven := []string{"KeyA", "KeyB", "KeyC", "KeyD", "KeyE", "KeyF", "KeyG"}
	one := []string{"KeyZ"}
	stored := func(id string) KeyboardMacro {
		steps := []KeyboardMacroStep{{Keys: seven, Delay: MinStepDelay}, {Keys: one, Delay: MinStepDelay}}
		return KeyboardMacro{ID: id, Name: id, Steps: steps}
	}
	macro := func(id string, steps ...[]string) map[string]any {
		sent := make([]any, len(steps))
		for i, keys := range steps {
			names := make([]any, len(keys))
			for j, key := range keys {
				names[j] = key
			}
			sent[i] = map[string]any{"keys": names, "delay": float64(MinStepDelay)}
		}
		return map[string]any{"id": id, "name": id, "steps": sent}
	}
	config = &Config{KeyboardMacros: []KeyboardMacro{stored("a"), stored("b")}}

	repairA := KeyboardMacrosParams{Macros: []any{macro("a", seven[:6], one), macro("b", one, seven)}}
	if _, err := setKeyboardMacros(repairA); err != nil {
		t.Fatalf("repairing macro a failed while macro b kept its stored 7-key step in another place: %v", err)
	}
	growA := KeyboardMacrosParams{Macros: []any{macro("a", seven, one), macro("b", one, seven)}}
	if _, err := setKeyboardMacros(growA); err == nil {
		t.Fatal("a step that changed to 7 keys was accepted, but a keyboard report holds 6")
	}
	copyB := KeyboardMacrosParams{Macros: []any{macro("a", seven[:6], one), macro("b", one, seven, seven)}}
	if _, err := setKeyboardMacros(copyB); err == nil {
		t.Fatal("a second copy of a stored 7-key step was accepted, but a keyboard report holds 6")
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
