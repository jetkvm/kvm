package usbgadget

import (
	"errors"
	"slices"
	"sort"
)

type endpointUse uint8

const (
	endpointData endpointUse = iota
	endpointIdle
)

const controllerINEndpoints = 9

func unreliableINEndpoint(n int) bool { return n == 6 || n == 8 }

var ErrEndpointLayout = errors.New("the USB controller cannot operate this combination of USB devices; turn a different set of devices on")

type endpointLayout struct {
	order       map[string]uint
	audioStatus bool
}

const movableOrderBase = 3100

var movableFunctions = []string{"camera", "audio", "serial_console"}

type plannedFunction struct {
	key string
	in  []endpointUse
}

func (u *UsbGadget) itemEndpoints(key string, item gadgetConfigItem, d Devices, l endpointLayout) []endpointUse {
	if key == "audio" {
		return audioEndpoints(d, l.audioStatus)
	}
	return item.in
}

func (u *UsbGadget) itemOrder(key string, item gadgetConfigItem, l endpointLayout) uint {
	if o, ok := l.order[key]; ok {
		return o
	}
	return item.order
}

func (u *UsbGadget) itemEnabled(key string, d Devices, external bool) bool {
	switch {
	case key == "absolute_mouse":
		return d.AbsoluteMouse
	case key == "relative_mouse":
		return d.RelativeMouse
	case key == "keyboard":
		return d.Keyboard
	case key == "mass_storage_base", key == "mass_storage_lun0":
		return d.MassStorage
	case key == "serial_console":
		return d.SerialConsole
	case key == "audio":
		return audioFunctionEnabled(d)
	case isCameraItem(key):
		return d.Camera
	}
	if u.configMap[key].external {
		return external
	}
	return true
}

func (u *UsbGadget) layoutFunctions(d Devices, external bool, l endpointLayout) []plannedFunction {
	type entry struct {
		plannedFunction
		order uint
	}
	var entries []entry
	for key, item := range u.configMap {
		if !u.itemEnabled(key, d, external) {
			continue
		}
		in := u.itemEndpoints(key, item, d, l)
		if len(in) == 0 {
			continue
		}
		entries = append(entries, entry{plannedFunction{key, in}, u.itemOrder(key, item, l)})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].order != entries[j].order {
			return entries[i].order < entries[j].order
		}
		return entries[i].key < entries[j].key
	})
	functions := make([]plannedFunction, len(entries))
	for i, e := range entries {
		functions[i] = e.plannedFunction
	}
	return functions
}

func (u *UsbGadget) assignEndpoints(functions []plannedFunction, serialOnUnreliable bool) (endpoints map[string][]int, externalSpare bool, ok bool) {
	endpoints = make(map[string][]int, len(functions))
	next := 1
	ok = true
	for _, f := range functions {
		if u.configMap[f.key].external && unreliableINEndpoint(next) {
			externalSpare = true
			next++
		}
		for _, use := range f.in {
			if use == endpointData && unreliableINEndpoint(next) && (!serialOnUnreliable || f.key != "serial_console") {
				ok = false
			}
			endpoints[f.key] = append(endpoints[f.key], next)
			next++
		}
	}
	if next-1 > controllerINEndpoints {
		ok = false
	}
	return endpoints, externalSpare, ok
}

func (u *UsbGadget) planEndpointLayout(d Devices, external bool) (endpointLayout, error) {
	statusOptions := []bool{false}
	if audioFunctionEnabled(d) {
		statusOptions = append(statusOptions, true)
	}
	for _, status := range statusOptions {
		var movable []string
		for _, key := range movableFunctions {
			item := u.configMap[key]
			if !u.itemEnabled(key, d, external) {
				continue
			}
			if len(u.itemEndpoints(key, item, d, endpointLayout{audioStatus: status})) == 0 {
				continue
			}
			movable = append(movable, key)
		}
		perms := permutations(movable)
		for _, serialOnUnreliable := range []bool{false, true} {
			for _, perm := range perms {
				l := endpointLayout{order: map[string]uint{}, audioStatus: status}
				for i, key := range perm {
					l.order[key] = movableOrderBase + uint(i)*100
				}
				if _, _, ok := u.assignEndpoints(u.layoutFunctions(d, external, l), serialOnUnreliable); ok {
					return l, nil
				}
			}
		}
	}
	return endpointLayout{}, ErrEndpointLayout
}

func permutations(keys []string) [][]string {
	if len(keys) <= 1 {
		return [][]string{slices.Clone(keys)}
	}
	var out [][]string
	for i := range keys {
		rest := append(slices.Clone(keys[:i]), keys[i+1:]...)
		for _, p := range permutations(rest) {
			out = append(out, append([]string{keys[i]}, p...))
		}
	}
	return out
}

func (u *UsbGadget) externalEnabled() bool {
	f := registeredExternalFunction()
	return f != nil && (f.Enabled == nil || f.Enabled())
}

// WithMediaDefaults adds the camera and microphone where they fit without
// displacing existing devices. Config loading runs before USB registration.
func WithMediaDefaults(saved Devices, external *ExternalFunction) Devices {
	u := UsbGadget{configMap: deepCopyConfigMap(defaultGadgetConfig)}
	if external != nil {
		u.configMap[external.Key] = external.configItem()
	}
	// Prefer the camera if only one new device fits.
	for _, media := range []Devices{{Camera: true, Microphone: true}, {Camera: true}, {Microphone: true}} {
		d := saved
		d.Camera = d.Camera || media.Camera
		d.Microphone = d.Microphone || media.Microphone
		if _, err := u.planEndpointLayout(d, external != nil); err == nil {
			return d
		}
	}
	return saved
}

func (u *UsbGadget) CheckDeviceSet(d Devices, external bool) error {
	u.configLock.Lock()
	defer u.configLock.Unlock()
	_, err := u.planEndpointLayout(d, external)
	return err
}

func (u *UsbGadget) CheckExternalFunction(external bool) error {
	u.configLock.Lock()
	defer u.configLock.Unlock()
	_, err := u.planEndpointLayout(u.enabledDevices, external)
	return err
}

type DeviceChange struct {
	Device  string `json:"device"`
	Enabled bool   `json:"enabled"`
}

var deviceSwitches = []struct {
	name      string
	on        func(*Devices) *bool
	mayTurnOn bool
}{
	{"mass_storage", func(d *Devices) *bool { return &d.MassStorage }, true},
	{"serial_console", func(d *Devices) *bool { return &d.SerialConsole }, false},
	{"relative_mouse", func(d *Devices) *bool { return &d.RelativeMouse }, false},
	{"absolute_mouse", func(d *Devices) *bool { return &d.AbsoluteMouse }, false},
	{"audio", func(d *Devices) *bool { return &d.Audio }, true},
	{"microphone", func(d *Devices) *bool { return &d.Microphone }, false},
	{"camera", func(d *Devices) *bool { return &d.Camera }, false},
}

const largestDeviceFix = 3

func (u *UsbGadget) DeviceSetFixes(d Devices, external bool, keep []string) [][]DeviceChange {
	u.configLock.Lock()
	defer u.configLock.Unlock()

	type toggle struct {
		change DeviceChange
		apply  func(*Devices, *bool)
	}
	var toggles []toggle
	for _, s := range deviceSwitches {
		on := *s.on(&d)
		if slices.Contains(keep, s.name) || (!on && !s.mayTurnOn) {
			continue
		}
		toggles = append(toggles, toggle{DeviceChange{s.name, !on}, func(d *Devices, _ *bool) { *s.on(d) = !on }})
	}
	if f := registeredExternalFunction(); f != nil && external && !slices.Contains(keep, f.Key) {
		toggles = append(toggles, toggle{DeviceChange{f.Key, false}, func(_ *Devices, external *bool) { *external = false }})
	}

	fixes := [][]DeviceChange{}
	for size := 1; size <= largestDeviceFix && len(fixes) == 0; size++ {
		for _, picked := range combinations(len(toggles), size) {
			changed, changedExternal := d, external
			fix := make([]DeviceChange, size)
			for i, t := range picked {
				toggles[t].apply(&changed, &changedExternal)
				fix[i] = toggles[t].change
			}
			if _, err := u.planEndpointLayout(changed, changedExternal); err == nil {
				fixes = append(fixes, fix)
			}
		}
	}
	return fixes
}

func combinations(n, size int) [][]int {
	if size == 0 {
		return [][]int{{}}
	}
	var out [][]int
	for first := 0; first+size <= n; first++ {
		for _, rest := range combinations(n-first-1, size-1) {
			picked := []int{first}
			for _, r := range rest {
				picked = append(picked, first+1+r)
			}
			out = append(out, picked)
		}
	}
	return out
}

func (u *UsbGadget) EffectiveDevices() Devices {
	u.configLock.Lock()
	defer u.configLock.Unlock()
	return u.effectiveDevices
}

func (u *UsbGadget) applyEndpointLayout() {
	d := u.enabledDevices
	l, err := u.planEndpointLayout(d, u.externalEnabled())
	for _, drop := range []func(*Devices){
		func(d *Devices) { d.Camera = false },
		func(d *Devices) { d.Microphone = false },
	} {
		if err == nil {
			break
		}
		u.log.Error().Err(err).Interface("devices", d).Msg("no USB endpoint layout fits; leaving out a device")
		drop(&d)
		l, err = u.planEndpointLayout(d, u.externalEnabled())
	}
	u.effectiveDevices = d
	u.layout = l
	if item, ok := u.configMap["audio"]; ok {
		item.attrs = audioAttrs(d, l.audioStatus)
		u.configMap["audio"] = item
	}
}
