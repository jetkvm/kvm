package usbgadget

import (
	"fmt"
	"os"
	"path"
	"strconv"
	"strings"
	"time"
)

func getUdcs() []string {
	var udcs []string

	files, err := os.ReadDir("/sys/devices/platform/usbdrd")
	if err != nil {
		return nil
	}

	for _, file := range files {
		if !file.IsDir() || !strings.HasSuffix(file.Name(), ".usb") {
			continue
		}
		udcs = append(udcs, file.Name())
	}

	return udcs
}

func (u *UsbGadget) WakeHost() error {
	return os.WriteFile(path.Join(udcClassPath, u.udc, "srp"), []byte("1"), 0200)
}

func (u *UsbGadget) IsBusSuspended() bool {
	link, err := os.ReadFile(path.Join("/sys/kernel/debug/usb", u.udc, "link_state"))
	return err == nil && strings.HasSuffix(strings.TrimSpace(string(link)), "Suspend")
}

// hidgDevicePath is the chardev used to verify HID function health after rebind.
const hidgDevicePath = "/dev/hidg0"

func (u *UsbGadget) rebindController(ignoreUnbindError bool) error {
	_ = softDisconnect(u.udc)

	err := os.WriteFile(path.Join(dwc3Path, "unbind"), []byte(u.udc), 0644)
	if err != nil && !ignoreUnbindError {
		return err
	}
	if err := u.bindController(); err != nil {
		return err
	}

	// The DWC3 controller on the RV1106 has a race condition where rapid
	// unbind→bind can leave HID chardevs (e.g. /dev/hidg0) permanently
	// returning ENXIO even though the sysfs entry and device node exist.
	// Verify the chardev is functional; if not, rebind once more with a
	// brief pause to allow the kernel to finish cleanup.
	if !isHidgChardevHealthy() {
		_ = os.WriteFile(path.Join(dwc3Path, "unbind"), []byte(u.udc), 0644)
		time.Sleep(100 * time.Millisecond)
		if err := u.bindController(); err != nil {
			return fmt.Errorf("retry bind after hidg verification failed: %w", err)
		}
	}

	return nil
}

func (u *UsbGadget) bindController() error {
	refreshed, err := u.refreshCameraFunction()
	if err != nil {
		return err
	}
	if err := os.WriteFile(path.Join(dwc3Path, "bind"), []byte(u.udc), 0644); err != nil {
		return err
	}
	if refreshed {
		return u.attachGadget()
	}
	return nil
}

func (u *UsbGadget) attachGadget() error {
	return os.WriteFile(path.Join(u.kvmGadgetPath, "UDC"), []byte(u.udc), 0644)
}

func softConnectPath(udc string) string {
	return path.Join(udcClassPath, udc, "soft_connect")
}

// dwc3RegdumpPath is the controller register dump debugfs exposes. JetKVM
// mounts debugfs from fstab.
func dwc3RegdumpPath(udc string) string {
	return path.Join("/sys/kernel/debug/usb", udc, "regdump")
}

// dwc3RunStop reads DCTL.RUN_STOP from a register dump. The bit is the
// pull-up: soft_connect clears it on "disconnect" and sets it on "connect",
// while the sysfs state and speed files keep their last value across both.
func dwc3RunStop(regdump []byte) (bool, error) {
	for _, line := range strings.Split(string(regdump), "\n") {
		name, value, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(name) != "DCTL" {
			continue
		}
		v, err := strconv.ParseUint(strings.TrimPrefix(strings.TrimSpace(value), "0x"), 16, 32)
		if err != nil {
			return false, fmt.Errorf("parse DCTL %q: %w", value, err)
		}
		return v&(1<<31) != 0, nil
	}
	return false, fmt.Errorf("DCTL not found in register dump")
}

// isPullupEnabled reports whether the controller presents the gadget to the
// host. Without a readable register dump it reports false, which makes the
// caller rebind as it always did before adoption existed.
func isPullupEnabled(udc string) bool {
	regdump, err := os.ReadFile(dwc3RegdumpPath(udc))
	if err != nil {
		return false
	}
	on, err := dwc3RunStop(regdump)
	return err == nil && on
}

func softDisconnect(udc string) error {
	err := os.WriteFile(softConnectPath(udc), []byte("disconnect"), 0644)
	if err == nil {
		time.Sleep(100 * time.Millisecond)
	}
	return err
}

func softConnect(udc string) error {
	return os.WriteFile(softConnectPath(udc), []byte("connect"), 0644)
}

func (u *UsbGadget) SoftReconnect() error {
	u.configLock.Lock()
	defer u.configLock.Unlock()

	return u.withHIDRebind(func() error {
		if err := softDisconnect(u.udc); err != nil {
			return err
		}
		// The host re-enumerates on reconnect, the same as after a rebind.
		u.resetHidHandover()
		return softConnect(u.udc)
	})
}

func isHidgChardevHealthy() bool {
	f, err := os.OpenFile(hidgDevicePath, os.O_RDWR, 0)
	if err != nil {
		return false
	}
	f.Close()
	return true
}

func (u *UsbGadget) rebindUsb(ignoreUnbindError bool) error {
	if !u.hasFunction() {
		return nil
	}
	u.log.Info().Str("udc", u.udc).Msg("rebinding USB gadget to UDC")
	// f_hid re-initialises the same cdev on every bind. Descriptors left open
	// from the previous bind would drop the fresh refcount to zero when they
	// are finally closed, and every open after that fails with ENXIO.
	u.ResetHIDFiles()
	if err := u.rebindController(ignoreUnbindError); err != nil {
		return err
	}
	u.resetHidHandover()
	time.Sleep(100 * time.Millisecond)
	if !u.IsGadgetAttachedToUDC() {
		return u.attachGadget()
	}
	return nil
}

// RebindUsb rebinds the USB gadget to the UDC.
func (u *UsbGadget) RebindUsb(ignoreUnbindError bool) error {
	return u.rebindUsbWith(func() error { return u.rebindUsb(ignoreUnbindError) })
}

// rebindUsbWith excludes descriptor admission for the entire public rebind.
// Configuration transactions use withHIDRebind while already holding configLock.
func (u *UsbGadget) rebindUsbWith(rebind func() error) error {
	u.configLock.Lock()
	defer u.configLock.Unlock()

	return u.withHIDRebind(rebind)
}

// withHIDRebind requires configLock and excludes HID access during a rebind.
func (u *UsbGadget) withHIDRebind(rebind func() error) error {
	// Drain complete keyboard transactions before excluding descriptor access.
	// Taking lifecycle first would deadlock a writer awaiting IO admission.
	keyboardMutex.Lock()
	defer keyboardMutex.Unlock()
	u.hidLifecycle.Lock()
	defer u.hidLifecycle.Unlock()
	// An open may outlive its caller's timeout. It must return and close its
	// old-generation descriptor before the controller can be rebound.
	if err := u.hidOpens.wait(hidOpenDrainTimeout); err != nil {
		return err
	}

	return rebind()
}

// GetUsbState returns the current state of the USB gadget
func (u *UsbGadget) GetUsbState() (state string) {
	stateFile := path.Join(udcClassPath, u.udc, "state")
	var buf [64]byte
	n, err := readSysfsSmall(stateFile, buf[:])
	if err != nil {
		if os.IsNotExist(err) {
			return "not attached"
		} else {
			u.log.Trace().Err(err).Msg("failed to read usb state")
		}
		return "unknown"
	}
	return strings.TrimSpace(string(buf[:n]))
}

// IsUDCBound checks if the UDC state is bound.
func (u *UsbGadget) IsUDCBound() (bool, error) {
	udcFilePath := path.Join(dwc3Path, u.udc)
	_, err := os.Stat(udcFilePath)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, fmt.Errorf("error checking USB emulation state: %w", err)
	}
	return true, nil
}

func (u *UsbGadget) IsGadgetAttachedToUDC() bool {
	content, err := os.ReadFile(path.Join(u.kvmGadgetPath, "UDC"))
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(content)) != ""
}

// SetEmulationEnabled enables or disables USB emulation after draining HID opens
// and closing cached handles, so no old descriptor survives the controller change.
func (u *UsbGadget) SetEmulationEnabled(enabled bool) error {
	return u.rebindUsbWith(func() error {
		bound, err := u.IsUDCBound()
		if err != nil {
			return err
		}
		// A repeated request must not close healthy HID handles or their LED reader.
		if bound == enabled {
			return nil
		}
		u.ResetHIDFiles()
		if enabled {
			return u.BindUDC()
		}
		return u.UnbindUDC()
	})
}

// BindUDC binds the gadget to the UDC.
func (u *UsbGadget) BindUDC() error {
	if err := u.bindController(); err != nil {
		return fmt.Errorf("error binding UDC: %w", err)
	}
	return nil
}

// UnbindUDC unbinds the gadget from the UDC.
func (u *UsbGadget) UnbindUDC() error {
	_ = softDisconnect(u.udc)
	err := os.WriteFile(path.Join(dwc3Path, "unbind"), []byte(u.udc), 0644)
	if err != nil {
		return fmt.Errorf("error unbinding UDC: %w", err)
	}
	return nil
}
