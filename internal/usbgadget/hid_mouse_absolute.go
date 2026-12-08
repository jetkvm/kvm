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
	0x16, 0x00, 0x00, //         Logical Minimum (0)
	0x26, 0xFF, 0x7F, //         Logical Maximum (32767)
	0x36, 0x00, 0x00, //         Physical Minimum (0)
	0x46, 0xFF, 0x7F, //         Physical Maximum (32767)
	0x75, 0x10, //         Report Size (16)
	0x95, 0x02, //         Report Count (2)
	0x81, 0x02, //         Input (Data, Var, Abs)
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
	if u.absMouseHidFile == nil {
		path, err := u.hidDevicePath("absolute_mouse")
		if err != nil {
			return err
		}
		u.absMouseHidFile, err = u.openWithTimeout(path, os.O_RDWR, 0666, 3*time.Second)
		if err != nil {
			return fmt.Errorf("failed to open %s: %w", path, err)
		}
	}

	_, err := u.writeWithTimeout(u.absMouseHidFile, data)
	if err != nil {
		u.logWithSuppression("absMouseWriteHidFile", 100, u.log, err, "failed to write to the absolute mouse")
		u.absMouseHidFile.Close()
		u.absMouseHidFile = nil
		return err
	}
	u.resetLogSuppressionCounter("absMouseWriteHidFile")
	return nil
}

func (u *UsbGadget) HasAbsoluteMouse() bool {
	return u.enabledDevices.AbsoluteMouse
}

const (
	absMouseMax              = 32767
	absMouseMoveStep         = 32
	absMouseRelativeReportID = 3
	absMouseButtonMask       = 0x1f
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
			err = u.absMouseWriteHidFile([]byte{absMouseRelativeReportID, u.absMouseRelativeButtons, byte(dx), byte(dy)})
		} else {
			err = u.absMouseReportLocked(absMouseMoved(u.absMouseX, dx), absMouseMoved(u.absMouseY, dy), u.absMouseButtons)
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

	if err := u.absMouseReportLocked(x, y, buttons); err != nil {
		return err
	}
	u.absMouseRelativeActive = false

	u.resetUserInputTime()
	return nil
}

func (u *UsbGadget) absMouseRelativeReport(mx int8, my int8, buttons uint8) error {
	if !u.enabledDevices.AbsoluteMouse {
		return nil
	}

	u.absMouseLock.Lock()
	defer u.absMouseLock.Unlock()

	if u.absMouseButtons != 0 {
		if err := u.absMouseReportLocked(u.absMouseX, u.absMouseY, 0); err != nil {
			return err
		}
	}
	buttons &= absMouseButtonMask
	if err := u.absMouseWriteHidFile([]byte{absMouseRelativeReportID, buttons, byte(mx), byte(my)}); err != nil {
		return err
	}
	u.absMouseRelativeButtons = buttons
	u.absMouseRelativeActive = true
	u.resetUserInputTime()
	return nil
}

func (u *UsbGadget) releaseAbsMouseRelativeButtonsLocked() error {
	if u.absMouseRelativeButtons == 0 {
		return nil
	}
	if err := u.absMouseWriteHidFile([]byte{absMouseRelativeReportID, 0, 0, 0}); err != nil {
		return err
	}
	u.absMouseRelativeButtons = 0
	return nil
}

func (u *UsbGadget) absMouseReportLocked(x int, y int, buttons uint8) error {
	if err := u.releaseAbsMouseRelativeButtonsLocked(); err != nil {
		return err
	}
	err := u.absMouseWriteHidFile([]byte{
		1,            // Report ID 1
		buttons,      // Buttons
		byte(x),      // X Low Byte
		byte(x >> 8), // X High Byte
		byte(y),      // Y Low Byte
		byte(y >> 8), // Y High Byte
	})
	if err != nil {
		return err
	}

	u.absMouseButtons, u.absMouseX, u.absMouseY = buttons, x, y
	if pressed := buttons != 0; pressed != u.absMousePressed {
		u.absMousePressed = pressed
		updateHidHandover(func(h *hidHandover) {
			h.AbsPressed, h.AbsX, h.AbsY = pressed, x, y
		})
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

	if err := u.releaseAbsMouseRelativeButtonsLocked(); err != nil {
		return err
	}
	if u.absMouseButtons == 0 {
		return nil
	}
	return u.absMouseReportLocked(u.absMouseX, u.absMouseY, 0)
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
