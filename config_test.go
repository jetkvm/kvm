package kvm

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jetkvm/kvm/internal/usbgadget"
)

func TestLoadConfigKeepsOneMouse(t *testing.T) {
	previousConfig, previousPath := config, configPath
	t.Cleanup(func() { config, configPath = previousConfig, previousPath })
	for _, c := range []struct {
		name  string
		saved string
		want  usbgadget.Devices
	}{
		{
			"both mice",
			`{"absolute_mouse":true,"relative_mouse":true,"keyboard":true,"mass_storage":true,"audio":false}`,
			usbgadget.Devices{AbsoluteMouse: true, Keyboard: true, MassStorage: true},
		},
		{
			"the relative mouse",
			`{"absolute_mouse":false,"relative_mouse":true,"keyboard":true,"mass_storage":true,"audio":false}`,
			usbgadget.Devices{RelativeMouse: true, Keyboard: true, MassStorage: true},
		},
	} {
		configPath = filepath.Join(t.TempDir(), "kvm_config.json")
		if err := os.WriteFile(configPath, []byte(`{"usb_devices":`+c.saved+`}`), 0o600); err != nil {
			t.Fatal(err)
		}
		config = nil
		LoadConfig()
		if *config.UsbDevices != c.want {
			t.Errorf("%s: loaded devices %+v, want %+v", c.name, *config.UsbDevices, c.want)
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
