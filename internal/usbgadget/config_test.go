package usbgadget

import (
	"strings"
	"testing"
)

func TestAudioGadgetConfigFollowsEnabledDevice(t *testing.T) {
	u := layoutTestGadget(Devices{Audio: false})
	u.applyEndpointLayout()
	if u.isGadgetConfigItemEnabled("audio") {
		t.Fatal("audio gadget should be disabled when audio device is disabled")
	}

	u.enabledDevices.Audio = true
	u.applyEndpointLayout()
	if !u.isGadgetConfigItemEnabled("audio") {
		t.Fatal("audio gadget should be enabled when audio device is enabled")
	}

	u.enabledDevices = Devices{Microphone: true}
	u.applyEndpointLayout()
	if !u.isGadgetConfigItemEnabled("audio") {
		t.Fatal("audio gadget should be enabled when only the microphone is enabled")
	}
	if attrs := u.configMap["audio"].attrs; attrs["c_chmask"] != "0" || attrs["p_chmask"] != "1" || attrs["p_srate"] != "16000" {
		t.Fatalf("microphone only: c_chmask %s p_chmask %s p_srate %s, want 0, 1 and 16000", attrs["c_chmask"], attrs["p_chmask"], attrs["p_srate"])
	}
}

func TestBaseGadgetConfigItemsAlwaysEnabled(t *testing.T) {
	u := &UsbGadget{}
	for _, item := range []string{"base", "base_info"} {
		if !u.isGadgetConfigItemEnabled(item) {
			t.Fatalf("%s should always be enabled", item)
		}
	}
}

func TestAudioFunctionIsNamedAfterTheProduct(t *testing.T) {
	audio := audioConfig
	audio.attrs = gadgetAttributes{}
	u := &UsbGadget{configMap: map[string]gadgetConfigItem{
		"base":      {attrs: gadgetAttributes{}},
		"base_info": {attrs: gadgetAttributes{}, configAttrs: gadgetAttributes{}},
		"audio":     audio,
	}}
	// The kernel drops the last character of a write without a trailing
	// newline, and its name field holds 31 bytes.
	cases := map[string]string{
		"Wireless MultiMedia Keyboard":         "Wireless MultiMedia Keyboard\n",
		"A product name longer than the field": "A product name longer than the \n",
		"":                                     "USB Audio\n",
		strings.Repeat("A", 29) + "é":          strings.Repeat("A", 29) + "é\n",
		strings.Repeat("A", 30) + "é":          strings.Repeat("A", 30) + "\n",
		strings.Repeat("界", 11):                strings.Repeat("界", 10) + "\n",
	}
	for product, want := range cases {
		u.customConfig = Config{Product: product}
		u.loadGadgetConfig()
		if got := u.configMap["audio"].attrs["function_name"]; got != want {
			t.Fatalf("%q: function_name = %q, want %q", product, got, want)
		}
	}
	if audioConfig.attrs["function_name"] != "JetKVM USB Emulation Device\n" {
		t.Fatal("the stock configuration should carry the stock product name")
	}
}

// A new USB layout rebuilds the audio function's attributes; the product name
// stays its name.
func TestAudioFunctionNameSurvivesALayoutChange(t *testing.T) {
	u := layoutTestGadget(Devices{Audio: true})
	u.customConfig = Config{Product: "Wireless MultiMedia Keyboard"}
	u.loadGadgetConfig()
	for _, d := range []Devices{{Audio: true, Microphone: true}, {Microphone: true}, {Audio: true}} {
		u.enabledDevices = d
		u.applyEndpointLayout()
		if got := u.configMap["audio"].attrs["function_name"]; got != "Wireless MultiMedia Keyboard\n" {
			t.Fatalf("%+v: function_name = %q", d, got)
		}
	}
}
