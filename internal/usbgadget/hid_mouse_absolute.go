package usbgadget

import (
	"fmt"
	"os"
	"time"
)

var absoluteMouseConfig = gadgetConfigItem{
	order:      1001,
	device:     "hid.usb1",
	path:       []string{"functions", "hid.usb1"},
	configPath: []string{"hid.usb1"},
	attrs: gadgetAttributes{
		"protocol":        "2",
		"subclass":        "0",
		"report_length":   "6",
		"no_out_endpoint": "1",
		"wakeup_on_write": "0",
	},
	reportDesc: absoluteMouseCombinedReportDesc,
	in:         []endpointUse{endpointData},
}

var absoluteMouseCombinedReportDesc = []byte{
	0x05, 0x01, // Usage Page (Generic Desktop Ctrls)
	0x09, 0x02, // Usage (Mouse)
	0xA1, 0x01, // Collection (Application)

	// Report ID 1: Absolute Mouse Movement
	0x85, 0x01, //     Report ID (1)
	0x09, 0x01, //     Usage (Pointer)
	0xA1, 0x00, //     Collection (Physical)
	// The left button and the position are in a Stylus collection. With the
	// relative pointer of report 3 on the same interface, macOS ignores a
	// button of this report that is outside such a collection. The In Range
	// bit is constant, so Linux does not take the device for a pen.
	0x05, 0x0D, //         Usage Page (Digitizer)
	0x09, 0x20, //         Usage (Stylus)
	0xA1, 0x02, //         Collection (Logical)
	0x05, 0x09, //             Usage Page (Button)
	0x19, 0x01, //             Usage Minimum (0x01)
	0x29, 0x01, //             Usage Maximum (0x01)
	0x15, 0x00, //             Logical Minimum (0)
	0x25, 0x01, //             Logical Maximum (1)
	0x75, 0x01, //             Report Size (1)
	0x95, 0x01, //             Report Count (1)
	0x81, 0x02, //             Input (Data, Var, Abs)
	0x05, 0x0D, //             Usage Page (Digitizer)
	0x09, 0x32, //             Usage (In Range)
	0x81, 0x03, //             Input (Cnst, Var, Abs)
	0x95, 0x06, //             Report Count (6)
	0x81, 0x03, //             Input (Cnst, Var, Abs)
	0x05, 0x01, //             Usage Page (Generic Desktop Ctrls)
	0x09, 0x30, //             Usage (X)
	0x09, 0x31, //             Usage (Y)
	0x16, 0x00, 0x00, //             Logical Minimum (0)
	0x26, 0xFF, 0x7F, //             Logical Maximum (32767)
	0x36, 0x00, 0x00, //             Physical Minimum (0)
	0x46, 0xFF, 0x7F, //             Physical Maximum (32767)
	0x75, 0x10, //             Report Size (16)
	0x95, 0x02, //             Report Count (2)
	0x81, 0x02, //             Input (Data, Var, Abs)
	0xC0, //         End Collection
	0xC0, //     End Collection

	// Report ID 2: Relative Wheel Movement
	0x85, 0x02, //     Report ID (2)
	0x09, 0x38, //     Usage (Wheel)
	0x15, 0x81, //     Logical Minimum (-127)
	0x25, 0x7F, //     Logical Maximum (127)
	0x35, 0x00, //     Physical Minimum (0) = Reset Physical Minimum
	0x45, 0x00, //     Physical Maximum (0) = Reset Physical Maximum
	0x75, 0x08, //     Report Size (8)
	0x95, 0x01, //     Report Count (1)
	0x81, 0x06, //     Input (Data, Var, Rel)
	0x05, 0x0C, //     Usage Page (Consumer)
	0x0A, 0x38, 0x02, // Usage (AC Pan)
	0x15, 0x81, //     Logical Minimum (-127)
	0x25, 0x7F, //     Logical Maximum (127)
	0x75, 0x08, //     Report Size (8)
	0x95, 0x01, //     Report Count (1)
	0x81, 0x06, //     Input (Data, Var, Rel)

	0xC0, // End Collection

	0x05, 0x01, // Usage Page (Generic Desktop Ctrls)
	0x09, 0x01, // Usage (Pointer)
	0xA1, 0x01, // Collection (Application)
	0x85, 0x03, //     Report ID (3)
	0x09, 0x01, //     Usage (Pointer)
	0xA1, 0x00, //     Collection (Physical)
	0x05, 0x09, //         Usage Page (Button)
	0x19, 0x01, //         Usage Minimum (0x01)
	0x29, 0x05, //         Usage Maximum (0x05)
	0x15, 0x00, //         Logical Minimum (0)
	0x25, 0x01, //         Logical Maximum (1)
	0x75, 0x01, //         Report Size (1)
	0x95, 0x05, //         Report Count (5)
	0x81, 0x02, //         Input (Data, Var, Abs)
	0x95, 0x01, //         Report Count (1)
	0x75, 0x03, //         Report Size (3)
	0x81, 0x03, //         Input (Cnst, Var, Abs)
	0x05, 0x01, //         Usage Page (Generic Desktop Ctrls)
	0x09, 0x30, //         Usage (X)
	0x09, 0x31, //         Usage (Y)
	0x15, 0x81, //         Logical Minimum (-127)
	0x25, 0x7F, //         Logical Maximum (127)
	0x75, 0x08, //         Report Size (8)
	0x95, 0x02, //         Report Count (2)
	0x81, 0x06, //         Input (Data, Var, Rel)
	0xC0, //     End Collection
	0xC0, // End Collection
}

func (u *UsbGadget) absMouseWriteHidFile(data []byte) error {
	_, err := u.absMouseWrite(data)
	return err
}

// absMouseWrite reports if the computer took the report. A write that times
// out is no error, because a computer that sleeps does not read, and sent is
// then false.
func (u *UsbGadget) absMouseWrite(data []byte) (sent bool, err error) {
	if u.absMouseHidFile == nil {
		path, err := u.hidDevicePath("absolute_mouse")
		if err != nil {
			return false, err
		}
		u.absMouseHidFile, err = u.openWithTimeout(path, os.O_RDWR, 0666, 3*time.Second)
		if err != nil {
			return false, fmt.Errorf("failed to open %s: %w", path, err)
		}
	}

	n, err := u.writeWithTimeout(u.absMouseHidFile, data)
	if err != nil {
		u.logWithSuppression("absMouseWriteHidFile", 100, u.log, err, "failed to write to the absolute mouse")
		u.absMouseHidFile.Close()
		u.absMouseHidFile = nil
		return false, err
	}
	u.resetLogSuppressionCounter("absMouseWriteHidFile")
	return n == len(data), nil
}

func (u *UsbGadget) HasAbsoluteMouse() bool {
	return u.enabledDevices.AbsoluteMouse
}

const (
	absMouseMax              = 32767
	absMouseMoveStep         = 32
	absMouseReportID         = 1
	absMouseRelativeReportID = 3
	absMouseButtonMask       = 0x1f
	absMouseLeftButton       = 0x01
	absMouseInRange          = 0x02
	// absMouseRelativeUnknown is no button of report 3. It says that the
	// computer can have any button of report 3 down.
	absMouseRelativeUnknown = 0x80
)

func absMouseMoved(position int, steps int8) int {
	moved := position + int(steps)*absMouseMoveStep
	if moved < 0 || moved > absMouseMax {
		return position - int(steps)*absMouseMoveStep
	}
	return moved
}

func (u *UsbGadget) MoveMouse(dx int8, dy int8) error {
	u.hidLifecycle.RLock()
	defer u.hidLifecycle.RUnlock()

	var err error
	switch {
	case u.enabledDevices.AbsoluteMouse:
		u.absMouseLock.Lock()
		if u.absMouseRelativeActive {
			err = u.absMouseSyncRelativeLocked(dx, dy)
		} else {
			u.absMouseX, u.absMouseY = absMouseMoved(u.absMouseX, dx), absMouseMoved(u.absMouseY, dy)
			err = u.absMouseSyncLocked()
		}
		u.absMouseLock.Unlock()
	case u.enabledDevices.RelativeMouse:
		u.relMouseLock.Lock()
		err = u.relMouseWriteHidFile([]byte{u.relMouseButtons, byte(dx), byte(dy), 0, 0})
		u.relMouseLock.Unlock()
	default:
		return nil
	}
	if err != nil {
		return err
	}
	u.resetUserInputTime()
	return nil
}

func (u *UsbGadget) AbsMouseReport(x int, y int, buttons uint8) error {
	u.hidLifecycle.RLock()
	defer u.hidLifecycle.RUnlock()

	if !u.enabledDevices.AbsoluteMouse {
		return nil
	}

	u.absMouseLock.Lock()
	defer u.absMouseLock.Unlock()

	buttons &= absMouseButtonMask
	u.absMouseRelativeActive = false
	u.absMouseX, u.absMouseY = x, y
	u.absMouseButtons = buttons & absMouseLeftButton
	u.absMouseRelativeButtons = buttons &^ absMouseLeftButton
	if err := u.absMouseSyncLocked(); err != nil {
		return err
	}

	u.resetUserInputTime()
	return nil
}

// absMouseRelativeReport is the pointer lock input. Pointer lock has all its
// buttons in report 3.
func (u *UsbGadget) absMouseRelativeReport(mx int8, my int8, buttons uint8) error {
	if !u.enabledDevices.AbsoluteMouse {
		return nil
	}

	u.absMouseLock.Lock()
	defer u.absMouseLock.Unlock()

	u.absMouseRelativeActive = true
	u.absMouseButtons, u.absMouseRelativeButtons = 0, buttons&absMouseButtonMask
	if err := u.absMouseSyncRelativeLocked(mx, my); err != nil {
		return err
	}
	u.resetUserInputTime()
	return nil
}

// absMouseSyncRelativeLocked sends a movement in report 3 with the buttons
// that the last pointer lock input asked for.
//
// A left button of report 1 that the computer still has down is released
// first, at the position that the computer has, so that the release moves
// nothing. When the pointer is far from that position, or the buttons of the
// computer are not known, that report 1 moves the pointer, so the buttons
// that the input does not hold are released before it. A report that the
// computer does not take ends the sequence, as in absMouseSyncLocked.
func (u *UsbGadget) absMouseSyncRelativeLocked(dx int8, dy int8) error {
	buttons := u.absMouseRelativeButtons
	if u.absMouseHostLeft != 0 {
		keep := u.absMouseRelativeHost
		if u.absMouseFar || keep == absMouseRelativeUnknown {
			keep &= buttons
		}
		if keep != u.absMouseRelativeHost {
			if sent, err := u.absMouseSendRelativeLocked(keep, 0, 0); err != nil || !sent {
				return err
			}
		}
		if sent, err := u.absMouseSendPositionLocked(u.absMouseHostX, u.absMouseHostY, 0); err != nil || !sent {
			return err
		}
	}
	_, err := u.absMouseSendRelativeLocked(buttons, dx, dy)
	return err
}

// absMouseSyncLocked sends what the last absolute input asked for and the
// computer does not have. The position and the left button are in report 1.
// Report 1 has no other button, so the other buttons are in report 3, without
// movement.
//
// The order keeps a button from acting at a wrong place. A press goes after
// the position. After pointer lock, the position is far from the pointer, so
// the buttons that the input does not hold are released before the position,
// or the move would be a drag. The same applies when the buttons of the
// computer are not known. A report that the computer does not take ends the
// sequence without an error, and the next call starts it again.
func (u *UsbGadget) absMouseSyncLocked() error {
	others := u.absMouseRelativeButtons
	// Report 3 never has the left button in absolute mode.
	keep := u.absMouseRelativeHost &^ absMouseLeftButton
	if u.absMouseFar || u.absMouseRelativeHost == absMouseRelativeUnknown {
		keep &= others
	}
	if keep != u.absMouseRelativeHost {
		if sent, err := u.absMouseSendRelativeLocked(keep, 0, 0); err != nil || !sent {
			return err
		}
	}
	if sent, err := u.absMouseSendPositionLocked(u.absMouseX, u.absMouseY, u.absMouseButtons); err != nil || !sent {
		return err
	}
	if others != u.absMouseRelativeHost {
		_, err := u.absMouseSendRelativeLocked(others, 0, 0)
		return err
	}
	return nil
}

// absMouseSendPositionLocked writes report 1 and records what the computer
// took. The record for adoption follows the left button of the computer.
func (u *UsbGadget) absMouseSendPositionLocked(x int, y int, left uint8) (sent bool, err error) {
	sent, err = u.absMouseWrite([]byte{
		absMouseReportID,
		left | absMouseInRange,
		byte(x),
		byte(x >> 8),
		byte(y),
		byte(y >> 8),
	})
	if !sent {
		return false, err
	}
	u.absMouseHostX, u.absMouseHostY = x, y
	u.absMouseFar = false
	if left != u.absMouseHostLeft {
		u.absMouseHostLeft = left
		pressed := left != 0
		updateHidHandover(func(h *hidHandover) {
			h.AbsPressed, h.AbsX, h.AbsY = pressed, x, y
		})
	}
	return true, nil
}

// absMouseSendRelativeLocked writes report 3 and records what the computer
// took.
func (u *UsbGadget) absMouseSendRelativeLocked(buttons uint8, dx int8, dy int8) (sent bool, err error) {
	sent, err = u.absMouseWrite([]byte{absMouseRelativeReportID, buttons, byte(dx), byte(dy)})
	if !sent {
		return false, err
	}
	u.absMouseRelativeHost = buttons
	if dx != 0 || dy != 0 {
		u.absMouseFar = true
	}
	return true, nil
}

// absMouseReleaseLocked releases the buttons that the computer has down. The
// left button is released at the position that the computer has. When the
// pointer is far from that position, this report 1 moves the pointer, so
// report 3 then goes first and the left button waits for it.
func (u *UsbGadget) absMouseReleaseLocked() error {
	u.absMouseButtons, u.absMouseRelativeButtons = 0, 0
	othersFirst := u.absMouseFar || u.absMouseRelativeHost == absMouseRelativeUnknown
	if othersFirst && u.absMouseRelativeHost != 0 {
		if sent, err := u.absMouseSendRelativeLocked(0, 0, 0); err != nil || !sent {
			return err
		}
	}
	if u.absMouseHostLeft != 0 {
		if _, err := u.absMouseSendPositionLocked(u.absMouseHostX, u.absMouseHostY, 0); err != nil {
			return err
		}
	}
	if u.absMouseRelativeHost != 0 {
		_, err := u.absMouseSendRelativeLocked(0, 0, 0)
		return err
	}
	return nil
}

func (u *UsbGadget) releaseAbsMouseButtons() error {
	u.hidLifecycle.RLock()
	defer u.hidLifecycle.RUnlock()

	if !u.enabledDevices.AbsoluteMouse {
		return nil
	}

	u.absMouseLock.Lock()
	defer u.absMouseLock.Unlock()

	return u.absMouseReleaseLocked()
}

func (u *UsbGadget) AbsMouseWheelReport(wheelY int8, wheelX int8) error {
	u.hidLifecycle.RLock()
	defer u.hidLifecycle.RUnlock()

	if !u.enabledDevices.AbsoluteMouse {
		return nil
	}

	u.absMouseLock.Lock()
	defer u.absMouseLock.Unlock()

	// Only send a report if at least one value is non-zero
	if wheelY == 0 && wheelX == 0 {
		return nil
	}

	err := u.absMouseWriteHidFile([]byte{
		2,            // Report ID 2
		byte(wheelY), // Wheel Y (signed)
		byte(wheelX), // Wheel X / AC Pan (signed)
	})

	u.resetUserInputTime()
	return err
}
