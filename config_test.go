package kvm

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/guregu/null/v6"
	"github.com/jetkvm/kvm/internal/native"
	"github.com/jetkvm/kvm/internal/network/types"

	"github.com/jetkvm/kvm/internal/usbgadget"
)

func TestRedactConfigForDiagnosticsLeavesOutSecrets(t *testing.T) {
	proxy := "http://proxy-user:secret-proxy-password@proxy:3128"
	original := &Config{
		CloudToken:     "secret-cloud-token",
		LocalAuthToken: "secret-local-auth-token",
		HashedPassword: "secret-hashed-password",
		VNCPassword:    "secretvn",
		GoogleIdentity: "secret-google-identity",
		MqttConfig:     &MQTTConfig{Username: "mqtt-user", Password: "secret-mqtt-password"},
		NetworkConfig:  &types.NetworkConfig{HTTPProxy: null.StringFrom(proxy)},
		APIAccess: APIAccessConfig{Tokens: []APIToken{
			{ID: "token-id", Name: "token-name", Role: APIRoleControl, Client: "token-client", Hash: "secret-token-hash"},
		}},
	}

	redacted := redactConfigForDiagnostics(original)
	data, err := json.Marshal(redacted)
	if err != nil {
		t.Fatal(err)
	}
	out := string(data)
	for _, secret := range []string{
		"secret-cloud-token",
		"secret-local-auth-token",
		"secret-hashed-password",
		"secretvn",
		"secret-google-identity",
		"secret-mqtt-password",
		"secret-proxy-password",
		"secret-token-hash",
	} {
		if strings.Contains(out, secret) {
			t.Errorf("diagnostics config contains %q: %s", secret, out)
		}
	}
	for _, kept := range []string{"mqtt-user", "proxy-user", "token-id", "token-name", "token-client"} {
		if !strings.Contains(out, kept) {
			t.Errorf("diagnostics config lost %q: %s", kept, out)
		}
	}

	if original.CloudToken != "secret-cloud-token" ||
		original.LocalAuthToken != "secret-local-auth-token" ||
		original.HashedPassword != "secret-hashed-password" ||
		original.VNCPassword != "secretvn" ||
		original.GoogleIdentity != "secret-google-identity" ||
		original.MqttConfig.Password != "secret-mqtt-password" ||
		original.NetworkConfig.HTTPProxy.String != proxy ||
		original.APIAccess.Tokens[0].Hash != "secret-token-hash" {
		t.Errorf("redacting changed the running config: %+v", original)
	}
}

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

func TestLoadConfigUSBMedia(t *testing.T) {
	previousConfig, previousPath := config, configPath
	t.Cleanup(func() { config, configPath = previousConfig, previousPath })
	for _, c := range []struct {
		name, saved        string
		camera, microphone bool
	}{
		{"first boot", "", true, true},
		{"no USB settings", `{}`, true, true},
		{"older keyboard-only layout", `{"usb_devices":{"keyboard":true,"absolute_mouse":false,"relative_mouse":false,"mass_storage":false,"audio":false}}`, false, false},
		{"previous defaults", `{"usb_devices":{"camera":false,"microphone":false}}`, false, false},
		{"camera only", `{"usb_devices":{"camera":true,"microphone":false}}`, true, false},
		{"microphone only", `{"usb_devices":{"camera":false,"microphone":true}}`, false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			configPath = filepath.Join(t.TempDir(), "kvm_config.json")
			if c.saved != "" {
				if err := os.WriteFile(configPath, []byte(c.saved), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			config = nil
			LoadConfig()
			d := config.UsbDevices
			if d.Camera != c.camera || d.Microphone != c.microphone {
				t.Errorf("loaded camera=%t microphone=%t, want camera=%t microphone=%t", d.Camera, d.Microphone, c.camera, c.microphone)
			}
			if c.saved != "" {
				data, err := os.ReadFile(configPath)
				if err != nil || string(data) != c.saved {
					t.Errorf("startup changed the saved config: %s, %v", data, err)
				}
			}
		})
	}
}

func TestLoadConfigMovesJetKVMEDIDsFromJETToCID(t *testing.T) {
	previousConfig, previousPath := config, configPath
	t.Cleanup(func() { config, configPath = previousConfig, previousPath })
	// What earlier firmware stored: its default and its "Vertical 8:9" preset,
	// both with the manufacturer ID JET.
	const jetDefault = "00FFFFFFFFFFFF0028B4010001EEFFC0302301038047287856EE91A3544C99260F5054000000D1C081C0318001010101010101010101023A801871382D40582C4500C48E2100001E773300A050D02B2030203500122C2100001A000000FD00174C0F5111000A202020202020000000FC004A65744B564D2076310A20202001D5020322D1431004012309070783010000E200CFE40D100401E305000065030C001000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000CF"
	const jet8x9 = "00FFFFFFFFFFFF0028B404000101010101240104802F347856EE91A3544C99260F5054210800D1C0A9C081C081800101010101010101E73100A050A0295030203A00D20C1200001A023A801871382D40582C4500D20C1200001E000000FD00324B285F0F010A202020202000000000FC004A65744B564D203878390A2020011402031041419023097F0765030C001000011D007251D01E206E285500D20C1200001E000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000BB"
	// A custom EDID with the manufacturer ID JET that is neither of them.
	const custom = "00ffffffffffff0028b401000100000001220103802213780aee95a3544c99260f505400000001010101010101010101010101010101662156aa51002030468f350058c21000001e000000fc004a65744b564d20313336367837000000fd00384c1e530a002020202020202000000010002020202020202020202020202000d0"
	for _, c := range []struct {
		name, saved, want string
	}{
		{"JET default", jetDefault, native.DefaultEDID},
		{"JET default in lowercase", strings.ToLower(jetDefault), native.DefaultEDID},
		{"JET 8:9 preset", jet8x9, vertical8x9EDID},
		{"JET 8:9 preset in lowercase", strings.ToLower(jet8x9), vertical8x9EDID},
		{"custom JET EDID", custom, custom},
	} {
		configPath = filepath.Join(t.TempDir(), "kvm_config.json")
		if err := os.WriteFile(configPath, []byte(`{"hdmi_edid_string":"`+c.saved+`"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		config = nil
		LoadConfig()
		if config.EdidString != c.want {
			t.Errorf("%s: loaded EDID %.40s..., want %.40s...", c.name, config.EdidString, c.want)
		}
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

func TestLoadConfigPointerType(t *testing.T) {
	previousConfig, previousPath := config, configPath
	t.Cleanup(func() { config, configPath = previousConfig, previousPath })
	for saved, want := range map[string]usbgadget.PointerType{
		`{}`:                             usbgadget.PointerMouse,
		`{"usb_pointer_type":"touch"}`:   usbgadget.PointerTouch,
		`{"usb_pointer_type":"gamepad"}`: usbgadget.PointerMouse,
	} {
		configPath = filepath.Join(t.TempDir(), "kvm_config.json")
		if err := os.WriteFile(configPath, []byte(saved), 0o600); err != nil {
			t.Fatal(err)
		}
		config = nil
		LoadConfig()
		if config.UsbPointerType != want {
			t.Errorf("%s: pointer type %q, want %q", saved, config.UsbPointerType, want)
		}
		if got := effectiveUsbDevices().PointerType; got != want {
			t.Errorf("%s: the gadget gets %q, want %q", saved, got, want)
		}
	}
}

func TestSaveConfigNeverLeavesAPartialFile(t *testing.T) {
	previousConfig, previousPath := config, configPath
	t.Cleanup(func() { config, configPath = previousConfig, previousPath })
	configPath = filepath.Join(t.TempDir(), "kvm_config.json")
	stored := getDefaultConfig()
	stored.HashedPassword = "password-hash"
	config = &stored
	if err := SaveConfig(); err != nil {
		t.Fatal(err)
	}

	info, err := os.Stat(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Errorf("the config has mode %o, want 600", mode)
	}

	saved, stopped := make(chan error, 1), make(chan struct{})
	t.Cleanup(func() { <-stopped })
	go func() {
		defer close(stopped)
		for range 200 {
			if err := SaveConfig(); err != nil {
				saved <- err
				return
			}
		}
		saved <- nil
	}()
	for {
		data, err := os.ReadFile(configPath)
		if err != nil {
			t.Fatal(err)
		}
		var read Config
		if err := json.Unmarshal(data, &read); err != nil {
			t.Fatalf("read %d bytes during a save: %v", len(data), err)
		}
		if read.HashedPassword != stored.HashedPassword {
			t.Fatal("the password is missing during a save")
		}
		select {
		case err := <-saved:
			if err != nil {
				t.Fatal(err)
			}
			return
		default:
		}
	}
}

func TestFactoryResetStopsLaterSaves(t *testing.T) {
	previousConfig, previousPath := config, configPath
	t.Cleanup(func() { config, configPath, configRemoved = previousConfig, previousPath, false })
	// removeUserData also stops later saves of the extra CA file.
	extraCAMu.Lock()
	previousResetting := extraCAResetting
	extraCAMu.Unlock()
	t.Cleanup(func() {
		extraCAMu.Lock()
		defer extraCAMu.Unlock()
		extraCAResetting = previousResetting
	})
	configPath = filepath.Join(t.TempDir(), "kvm_config.json")
	stored := getDefaultConfig()
	config = &stored
	if err := SaveConfig(); err != nil {
		t.Fatal(err)
	}

	if errs := removeUserData([]string{configPath}); len(errs) > 0 {
		t.Fatal(errs)
	}
	if err := SaveConfig(); err == nil {
		t.Error("a save after the reset reports success")
	}
	if _, err := os.Stat(configPath); !os.IsNotExist(err) {
		t.Errorf("the config exists after the reset: %v", err)
	}
}
