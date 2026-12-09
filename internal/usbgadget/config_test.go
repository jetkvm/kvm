package usbgadget

import "testing"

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
	for _, item := range []string{"base", "base_info", "wake_hid"} {
		if !u.isGadgetConfigItemEnabled(item) {
			t.Fatalf("%s should always be enabled", item)
		}
	}
}
