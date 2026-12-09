package kvm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jetkvm/kvm/internal/native"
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

func TestLoadConfigMovesJetKVMEDIDsToTheTSBManufacturerID(t *testing.T) {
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
