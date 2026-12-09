package usbgadget

import (
	"slices"
	"testing"
)

func externalTestGadget(devices Devices) (*UsbGadget, *ExternalFunction) {
	f := &ExternalFunction{Key: "external", Instance: "external", Order: 5000}
	u := layoutTestGadget(devices)
	u.configMap[f.Key] = f.configItem()
	return u, f
}

func withExternalFunction(t *testing.T, f *ExternalFunction) {
	previous := registeredExternalFunction()
	externalFunctionLock.Lock()
	externalFunction = f
	externalFunctionLock.Unlock()
	t.Cleanup(func() {
		externalFunctionLock.Lock()
		externalFunction = previous
		externalFunctionLock.Unlock()
	})
}

func TestExternalFunctionINEndpoint(t *testing.T) {
	cases := []struct {
		name    string
		devices Devices
		want    []int
		spare   bool
	}{
		{"default devices", defaultUsbGadgetDevices, []int{5}, false},
		{"with the microphone", withDevices(func(d *Devices) { d.Microphone = true }), []int{7}, true},
		{"with the serial console and the microphone", withDevices(func(d *Devices) { d.SerialConsole, d.Microphone = true, true }), []int{9}, true},
	}
	for _, c := range cases {
		u, f := externalTestGadget(c.devices)
		withExternalFunction(t, f)
		u.externalReady = true
		u.applyEndpointLayout()
		got, spare, ok := u.assignEndpoints(u.layoutFunctions(u.effectiveDevices, true, u.layout), true)
		if !ok || spare != c.spare || !slices.Equal(got[f.Key], c.want) {
			t.Errorf("%s: endpoints %v spare %v ok %v, want %v spare %v", c.name, got[f.Key], spare, ok, c.want, c.spare)
		}
		if u.externalNeedsSpareIN() != c.spare {
			t.Errorf("%s: externalNeedsSpareIN %v, want %v", c.name, !c.spare, c.spare)
		}
	}
}

func TestExternalFunctionSwitchedOff(t *testing.T) {
	enabled := false
	prepared := 0
	withExternalFunction(t, &ExternalFunction{
		Key:      "external",
		Instance: "external",
		Order:    5000,
		Prepare:  func(bool) error { prepared++; return nil },
		Enabled:  func() bool { return enabled },
	})
	u := layoutTestGadget(defaultUsbGadgetDevices)
	u.configMap["external"] = registeredExternalFunction().configItem()

	u.externalReady = u.prepareExternalFunction()
	if u.externalReady || prepared != 0 {
		t.Fatalf("switched off: ready %v after %d Prepare calls", u.externalReady, prepared)
	}
	if u.isGadgetConfigItemEnabled("external") {
		t.Fatalf("switched off: the function is in the gadget configuration")
	}
}
