package usbgadget

import (
	"errors"
	"os"
	"time"
)

// USB state strings as reported by the kernel via sysfs.
const (
	USBStateNotAttached = "not attached"
	USBStateUnknown     = "unknown"
	USBStateDefault     = "default"
)

const USBEnumerationGracePeriod = 15 * time.Second

// EnumerationRecovery permits one rebind for a stalled enumeration. The poller
// owns it; transient states during that rebind must not rearm the attempt.
type EnumerationRecovery struct {
	since     time.Time
	attempted bool
}

func (r *EnumerationRecovery) ShouldAttempt(state string, desired, hostPresent, hostKnown bool, lastRecovery, now time.Time) bool {
	if state == USBStateConfigured || (hostKnown && !hostPresent) {
		r.attempted = false
	}
	if state != USBStateDefault || !desired || !hostKnown || !hostPresent {
		r.since = time.Time{}
		return false
	}
	if r.since.IsZero() {
		r.since = now
	}
	if r.attempted || now.Sub(r.since) < USBEnumerationGracePeriod ||
		(!lastRecovery.IsZero() && now.Sub(lastRecovery) < USBEnumerationGracePeriod) {
		return false
	}
	r.attempted = true
	return true
}

// USBRecoveryRetryInterval is the minimum interval between USB recovery attempts.
const USBRecoveryRetryInterval = 5 * time.Second

func IsUSBStateAttached(state string) bool {
	return state != USBStateNotAttached && state != USBStateUnknown
}

// ShouldAttemptUSBRecovery returns true if a USB gadget recovery should be attempted,
// based on the current USB state, whether emulation is desired, and rate limiting.
func ShouldAttemptUSBRecovery(state string, desired bool, lastAttempt time.Time, now time.Time) bool {
	if state != USBStateNotAttached || !desired {
		return false
	}

	return lastAttempt.IsZero() || now.Sub(lastAttempt) >= USBRecoveryRetryInterval
}

const USBStateConfigured = "configured"

const HidWriteTimeoutEscalationThreshold = 3

const HidWriteRecoveryRetryInterval = 30 * time.Second

func ShouldEscalateHidWriteRecovery(state string, desired bool, consecutiveTimeouts int, lastAttempt time.Time, now time.Time) bool {
	if state != USBStateConfigured || !desired {
		return false
	}

	if consecutiveTimeouts < HidWriteTimeoutEscalationThreshold {
		return false
	}

	return lastAttempt.IsZero() || now.Sub(lastAttempt) >= HidWriteRecoveryRetryInterval
}

var (
	ErrHidWriteRecoveryTried    = errors.New("keyboard reconnect already tried for this stall; keeping USB connected")
	ErrHostReadsNoHIDWithMedium = errors.New("host reads no HID report and a virtual medium is mounted; keeping USB connected")
)

func (u *UsbGadget) TakeHidWriteRecoveryAttempt() error {
	u.hidWriteStreakLock.Lock()
	attempted := u.hidWriteRecoveryAttempted
	u.hidWriteStreakLock.Unlock()
	if attempted {
		return ErrHidWriteRecoveryTried
	}
	if u.virtualMediumMounted() && u.mouseReportsTimeOut() {
		return ErrHostReadsNoHIDWithMedium
	}

	u.hidWriteStreakLock.Lock()
	defer u.hidWriteStreakLock.Unlock()
	u.hidWriteRecoveryAttempted = true
	return nil
}

func (u *UsbGadget) virtualMediumMounted() bool {
	image, err := u.GetMassStorageImage()
	return err == nil && image != ""
}

func (u *UsbGadget) mouseReportsTimeOut() bool {
	u.hidLifecycle.RLock()
	defer u.hidLifecycle.RUnlock()

	probed := false
	if u.enabledDevices.RelativeMouse {
		u.relMouseLock.Lock()
		timedOut := u.twoReportsTimeOut(&u.relMouseHidFile, "relative_mouse", []byte{u.relMouseButtons, 0, 0, 0, 0})
		u.relMouseLock.Unlock()
		if !timedOut {
			return false
		}
		probed = true
	}
	if u.enabledDevices.AbsoluteMouse {
		u.absMouseLock.Lock()
		report := []byte{2, 0, 0}
		if !u.hasAbsoluteWheel() {
			report, _ = encodePointer(u.pointerType, u.absMouseX, u.absMouseY, u.absMouseButtons, u.absMousePressed)
		}
		timedOut := u.twoReportsTimeOut(&u.absMouseHidFile, "absolute_mouse", report)
		u.absMouseLock.Unlock()
		if !timedOut {
			return false
		}
		probed = true
	}
	return probed
}

func (u *UsbGadget) twoReportsTimeOut(file **os.File, itemKey string, report []byte) bool {
	if *file == nil {
		path, err := u.hidDevicePath(itemKey)
		if err != nil {
			return false
		}
		if *file, err = u.openWithTimeout(path, os.O_RDWR, 0666, 3*time.Second); err != nil {
			*file = nil
			return false
		}
	}

	for range 2 {
		n, err := u.writeWithTimeout(*file, report)
		if err != nil {
			(*file).Close()
			*file = nil
			return false
		}
		if n != len(report) {
			return true
		}
	}
	return false
}

func (u *UsbGadget) keyboardReportWritten() {
	u.hidWriteStreakLock.Lock()
	defer u.hidWriteStreakLock.Unlock()

	if u.keyboardReportQueued {
		u.hidWriteRecoveryAttempted = false
	}
	u.keyboardReportQueued = true
}
