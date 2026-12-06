package usbgadget

import (
	"errors"
	"maps"
	"slices"
	"testing"

	"github.com/rs/zerolog"
)

func layoutTestGadget(devices Devices) *UsbGadget {
	log := zerolog.Nop()
	return &UsbGadget{enabledDevices: devices, configMap: deepCopyConfigMap(defaultGadgetConfig), log: &log}
}

func withDevices(change func(*Devices)) Devices {
	d := defaultUsbGadgetDevices
	change(&d)
	return d
}

func linkedEndpoints(u *UsbGadget) map[string][]int {
	endpoints := map[string][]int{}
	next := 1
	for _, entry := range u.getOrderedConfigItems() {
		if !u.isGadgetConfigItemEnabled(entry.key) || entry.item.configPath == nil {
			continue
		}
		for range u.itemEndpoints(entry.key, entry.item, u.effectiveDevices, u.layout) {
			endpoints[entry.key] = append(endpoints[entry.key], next)
			next++
		}
	}
	return endpoints
}

func TestEndpointLayoutOnTheDevice(t *testing.T) {
	cases := []struct {
		name    string
		devices Devices
		want    map[string][]int
		status  bool
	}{
		{
			name:    "camera, microphone and serial console without mass storage",
			devices: withDevices(func(d *Devices) { d.Camera, d.Microphone, d.SerialConsole, d.MassStorage = true, true, true, false }),
			want: map[string][]int{
				"keyboard": {1}, "absolute_mouse": {2}, "wake_hid": {3},
				"serial_console": {4, 5}, "camera": {6, 7}, "audio": {8, 9},
			},
			status: true,
		},
		{
			name:    "camera without mass storage",
			devices: withDevices(func(d *Devices) { d.Camera, d.MassStorage = true, false }),
			want:    map[string][]int{"wake_hid": {3}, "camera": {4, 5}},
		},
		{
			name:    "camera and microphone without mass storage",
			devices: withDevices(func(d *Devices) { d.Camera, d.Microphone, d.MassStorage = true, true, false }),
			want:    map[string][]int{"wake_hid": {3}, "camera": {4, 5}, "audio": {6, 7}},
			status:  true,
		},
		{
			name:    "camera with audio",
			devices: withDevices(func(d *Devices) { d.Camera, d.Audio = true, true }),
			want:    map[string][]int{"mass_storage_base": {4}, "audio": {5}, "camera": {6, 7}},
			status:  true,
		},
		{
			name:    "camera, microphone and serial console",
			devices: withDevices(func(d *Devices) { d.Camera, d.Microphone, d.SerialConsole = true, true, true }),
			want:    map[string][]int{"mass_storage_base": {4}, "serial_console": {5, 6}, "audio": {7}, "camera": {8, 9}},
		},
		{
			name:    "camera, microphone and serial console with the relative mouse",
			devices: withRelativeMouse(withDevices(func(d *Devices) { d.Camera, d.Microphone, d.SerialConsole = true, true, true })),
			want: map[string][]int{
				"keyboard": {1}, "relative_mouse": {2}, "wake_hid": {3},
				"mass_storage_base": {4}, "serial_console": {5, 6}, "audio": {7}, "camera": {8, 9},
			},
		},
	}
	for _, c := range cases {
		u := layoutTestGadget(c.devices)
		u.applyEndpointLayout()
		if u.effectiveDevices != c.devices {
			t.Errorf("%s: a device was left out: %+v", c.name, u.effectiveDevices)
			continue
		}
		if u.layout.audioStatus != c.status {
			t.Errorf("%s: audio status endpoint %v, want %v", c.name, u.layout.audioStatus, c.status)
		}
		attrs := u.configMap["audio"].attrs
		if attrs["c_mute_present"] != "0" || attrs["c_volume_present"] != "0" {
			t.Errorf("%s: the speaker has host controls the device does not apply", c.name)
		}
		got := linkedEndpoints(u)
		for key, want := range c.want {
			if !slices.Equal(got[key], want) {
				t.Errorf("%s: %s on IN endpoints %v, want %v (all: %v)", c.name, key, got[key], want, got)
			}
		}
	}
}

func TestEndpointLayoutRejectsWhatDoesNotFit(t *testing.T) {
	f := &ExternalFunction{Key: "external", Instance: "external", Order: 5000}
	withExternalFunction(t, f)
	cases := []struct {
		name     string
		devices  Devices
		external bool
	}{
		{"camera without audio", withDevices(func(d *Devices) { d.Camera = true }), false},
		{"camera and serial console without audio", withDevices(func(d *Devices) { d.Camera, d.SerialConsole = true, true }), false},
		{"camera, microphone, serial console and OS Services without mass storage", withDevices(func(d *Devices) { d.Camera, d.Microphone, d.SerialConsole, d.MassStorage = true, true, true, false }), true},
		{"every device and OS Services", withDevices(func(d *Devices) { d.Camera, d.Microphone, d.SerialConsole, d.Audio = true, true, true, true }), true},
	}
	for _, c := range cases {
		u := layoutTestGadget(c.devices)
		u.configMap[f.Key] = f.configItem()
		if _, err := u.planEndpointLayout(c.devices, c.external); !errors.Is(err, ErrEndpointLayout) {
			t.Errorf("%s: got %v, want ErrEndpointLayout", c.name, err)
		}
	}
}

func TestEndpointLayoutLeavesOutTheCameraFirst(t *testing.T) {
	f := &ExternalFunction{Key: "os_services", Instance: "external", Order: 5000}
	withExternalFunction(t, f)
	devices := withDevices(func(d *Devices) { d.Camera, d.Microphone, d.SerialConsole, d.MassStorage = true, true, true, false })
	u := layoutTestGadget(devices)
	u.configMap[f.Key] = f.configItem()
	u.applyEndpointLayout()
	want := devices
	want.Camera = false
	if u.effectiveDevices != want {
		t.Fatalf("effective devices %+v, want %+v", u.effectiveDevices, want)
	}
	if u.isGadgetConfigItemEnabled("camera") || u.isGadgetConfigItemEnabled("camera_frame_720p") {
		t.Fatal("the camera is still in the gadget configuration")
	}
}

var releasedAudioAttrs = gadgetAttributes{
	"c_chmask":         "3",
	"c_srate":          "48000",
	"c_ssize":          "2",
	"p_chmask":         "0",
	"c_mute_present":   "0",
	"c_volume_present": "0",
	"p_mute_present":   "0",
	"p_volume_present": "0",
}

func TestEndpointLayoutKeepsGadgetsWithoutCameraOrMicrophone(t *testing.T) {
	for set := 0; set < 1<<6; set++ {
		devices := Devices{
			AbsoluteMouse: set&1 != 0,
			RelativeMouse: set&2 != 0,
			Keyboard:      set&4 != 0,
			MassStorage:   set&8 != 0,
			SerialConsole: set&16 != 0,
			Audio:         set&32 != 0,
		}
		if devices.AbsoluteMouse && devices.RelativeMouse {
			continue
		}
		u := layoutTestGadget(devices)
		before := u.getOrderedConfigItems()
		u.applyEndpointLayout()
		if u.effectiveDevices != devices || u.layout.audioStatus {
			t.Errorf("%+v: effective %+v, audio status %v", devices, u.effectiveDevices, u.layout.audioStatus)
		}
		after := u.getOrderedConfigItems()
		var keysBefore, keysAfter []string
		for i := range before {
			if u.isGadgetConfigItemEnabled(before[i].key) {
				keysBefore = append(keysBefore, before[i].key)
			}
			if u.isGadgetConfigItemEnabled(after[i].key) {
				keysAfter = append(keysAfter, after[i].key)
			}
		}
		if !slices.Equal(keysBefore, keysAfter) {
			t.Errorf("%+v: function order changed from %v to %v", devices, keysBefore, keysAfter)
		}
		if devices.Audio && !maps.Equal(u.configMap["audio"].attrs, releasedAudioAttrs) {
			t.Errorf("%+v: audio attributes %v, want %v", devices, u.configMap["audio"].attrs, releasedAudioAttrs)
		}
	}
}

func TestEndpointLayoutNumbers(t *testing.T) {
	f := &ExternalFunction{Key: "os_services", Instance: "external", Order: 5000}
	withExternalFunction(t, f)
	cameraAndMicrophone := withDevices(func(d *Devices) { d.Camera, d.Microphone = true, true })
	cases := []struct {
		name     string
		devices  Devices
		external bool
		want     map[string][]int
		spare    bool
	}{
		{
			name:    "default devices",
			devices: defaultUsbGadgetDevices,
			want:    map[string][]int{"keyboard": {1}, "absolute_mouse": {2}, "wake_hid": {3}, "mass_storage_base": {4}},
		},
		{
			name:    "default devices with the relative mouse",
			devices: withRelativeMouse(defaultUsbGadgetDevices),
			want:    map[string][]int{"keyboard": {1}, "relative_mouse": {2}, "wake_hid": {3}, "mass_storage_base": {4}},
		},
		{
			name:    "camera and microphone",
			devices: cameraAndMicrophone,
			want: map[string][]int{
				"keyboard": {1}, "absolute_mouse": {2}, "wake_hid": {3}, "mass_storage_base": {4}, "audio": {5}, "camera": {6, 7},
			},
		},
		{
			name:    "camera, microphone and serial console",
			devices: withDevices(func(d *Devices) { d.Camera, d.Microphone, d.SerialConsole = true, true, true }),
			want: map[string][]int{
				"keyboard": {1}, "absolute_mouse": {2}, "wake_hid": {3}, "mass_storage_base": {4},
				"serial_console": {5, 6}, "audio": {7}, "camera": {8, 9},
			},
		},
		{
			name:     "camera, microphone and OS Services",
			devices:  cameraAndMicrophone,
			external: true,
			want: map[string][]int{
				"keyboard": {1}, "absolute_mouse": {2}, "wake_hid": {3}, "mass_storage_base": {4}, "audio": {5}, "camera": {6, 7},
				"os_services": {9},
			},
			spare: true,
		},
	}
	for _, c := range cases {
		u := layoutTestGadget(c.devices)
		u.configMap[f.Key] = f.configItem()
		l, err := u.planEndpointLayout(c.devices, c.external)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		got, spare, _ := u.assignEndpoints(u.layoutFunctions(c.devices, c.external, l), true)
		if !maps.EqualFunc(got, c.want, slices.Equal) || spare != c.spare {
			t.Errorf("%s: IN endpoints %v spare %v, want %v spare %v", c.name, got, spare, c.want, c.spare)
		}
	}
}

func fixNames(fixes [][]DeviceChange) []string {
	var names []string
	for _, fix := range fixes {
		name := ""
		for _, c := range fix {
			if c.Enabled {
				name += "+" + c.Device
			} else {
				name += "-" + c.Device
			}
		}
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func TestDeviceSetFixesNameTheSmallestChanges(t *testing.T) {
	f := &ExternalFunction{Key: "os_services", Instance: "external", Order: 5000}
	withExternalFunction(t, f)
	cases := []struct {
		name     string
		devices  Devices
		external bool
		keep     []string
		want     []string
	}{
		{
			name:     "camera and microphone for a KVM with serial console and OS Services",
			devices:  withDevices(func(d *Devices) { d.Camera, d.Microphone, d.SerialConsole = true, true, true }),
			external: true,
			keep:     []string{"camera", "microphone"},
			want:     []string{"-os_services", "-serial_console"},
		},
		{
			name:     "OS Services for a KVM with camera, microphone and serial console, without mass storage",
			devices:  withDevices(func(d *Devices) { d.Camera, d.Microphone, d.SerialConsole, d.MassStorage = true, true, true, false }),
			external: true,
			keep:     []string{"os_services"},
			want:     []string{"-absolute_mouse", "-camera", "-microphone", "-serial_console"},
		},
		{
			name:    "camera without audio",
			devices: withDevices(func(d *Devices) { d.Camera = true }),
			keep:    []string{"camera"},
			want:    []string{"+audio", "-absolute_mouse", "-mass_storage"},
		},
		{
			name:    "serial console with camera",
			devices: withDevices(func(d *Devices) { d.Camera, d.SerialConsole = true, true }),
			keep:    []string{"serial_console"},
			want:    []string{"+audio", "-absolute_mouse", "-camera", "-mass_storage"},
		},
		{
			name:    "both mice",
			devices: withDevices(func(d *Devices) { d.RelativeMouse = true }),
			want:    []string{"-absolute_mouse", "-relative_mouse"},
		},
	}
	for _, c := range cases {
		u := layoutTestGadget(c.devices)
		u.configMap[f.Key] = f.configItem()
		if got := fixNames(u.DeviceSetFixes(c.devices, c.external, c.keep)); !slices.Equal(got, c.want) {
			t.Errorf("%s: fixes %v, want %v", c.name, got, c.want)
		}
	}
}

func TestDeviceSetFixesMakeEverySetWork(t *testing.T) {
	f := &ExternalFunction{Key: "os_services", Instance: "external", Order: 5000}
	withExternalFunction(t, f)
	for set := 0; set < 1<<9; set++ {
		devices := Devices{
			AbsoluteMouse: set&1 != 0,
			RelativeMouse: set&2 != 0,
			Keyboard:      set&4 != 0,
			MassStorage:   set&8 != 0,
			SerialConsole: set&16 != 0,
			Audio:         set&32 != 0,
			Camera:        set&64 != 0,
			Microphone:    set&128 != 0,
		}
		external := set&256 != 0
		u := layoutTestGadget(devices)
		u.configMap[f.Key] = f.configItem()
		err := u.CheckDeviceSet(devices, external)
		if twoMice := devices.AbsoluteMouse && devices.RelativeMouse; errors.Is(err, ErrTwoMice) != twoMice {
			t.Errorf("%+v external=%v: CheckDeviceSet %v", devices, external, err)
		}
		if err == nil {
			continue
		}
		fixes := u.DeviceSetFixes(devices, external, nil)
		if len(fixes) == 0 {
			t.Errorf("%+v external=%v: no fix", devices, external)
		}
		for _, fix := range fixes {
			changed, changedExternal := devices, external
			for _, c := range fix {
				switch c.Device {
				case "absolute_mouse":
					changed.AbsoluteMouse = c.Enabled
				case "relative_mouse":
					changed.RelativeMouse = c.Enabled
				case "mass_storage":
					changed.MassStorage = c.Enabled
				case "serial_console":
					changed.SerialConsole = c.Enabled
				case "audio":
					changed.Audio = c.Enabled
				case "camera":
					changed.Camera = c.Enabled
				case "microphone":
					changed.Microphone = c.Enabled
				case "os_services":
					changedExternal = c.Enabled
				default:
					t.Errorf("%+v external=%v: fix changes %q", devices, external, c.Device)
				}
				if c.Enabled && (c.Device == "absolute_mouse" || c.Device == "relative_mouse") {
					t.Errorf("%+v external=%v: fix %v turns a mouse on", devices, external, fix)
				}
			}
			if err := u.CheckDeviceSet(changed, changedExternal); err != nil {
				t.Errorf("%+v external=%v: fix %v does not work", devices, external, fix)
			}
		}
	}
}
