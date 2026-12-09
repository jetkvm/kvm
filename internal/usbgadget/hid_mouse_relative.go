package usbgadget

import (
	"errors"
	"fmt"
	"os"
	"time"
)

var relativeMouseConfig = gadgetConfigItem{
	order:      1002,
	device:     "hid.usb2",
	path:       []string{"functions", "hid.usb2"},
	configPath: []string{"hid.usb2"},
	attrs: gadgetAttributes{
		"protocol":        "2",
		"subclass":        "1",
		"report_length":   "5",
		"no_out_endpoint": "1",
		"wakeup_on_write": "0",
	},
	reportDesc: relativeMouseCombinedReportDesc,
	in:         []endpointUse{endpointData},
}

// from: https://github.com/NicoHood/HID/blob/b16be57caef4295c6cd382a7e4c64db5073647f7/src/SingleReport/BootMouse.cpp#L26
var relativeMouseCombinedReportDesc = []byte{
	0x05, 0x01, // USAGE_PAGE (Generic Desktop)	  54
	0x09, 0x02, // USAGE (Mouse)
	0xa1, 0x01, // COLLECTION (Application)

	// Pointer and Physical are required by Apple Recovery
	0x09, 0x01, // USAGE (Pointer)
	0xa1, 0x00, // COLLECTION (Physical)

	// 8 Buttons
	0x05, 0x09, // USAGE_PAGE (Button)
	0x19, 0x01, // USAGE_MINIMUM (Button 1)
	0x29, 0x08, // USAGE_MAXIMUM (Button 8)
	0x15, 0x00, // LOGICAL_MINIMUM (0)
	0x25, 0x01, // LOGICAL_MAXIMUM (1)
	0x95, 0x08, // REPORT_COUNT (8)
	0x75, 0x01, // REPORT_SIZE (1)
	0x81, 0x02, // INPUT (Data,Var,Abs)

	// X, Y, Wheel
	0x05, 0x01, // USAGE_PAGE (Generic Desktop)
	0x09, 0x30, // USAGE (X)
	0x09, 0x31, // USAGE (Y)
	0x09, 0x38, // USAGE (Wheel)
	0x15, 0x81, // LOGICAL_MINIMUM (-127)
	0x25, 0x7f, // LOGICAL_MAXIMUM (127)
	0x75, 0x08, // REPORT_SIZE (8)
	0x95, 0x03, // REPORT_COUNT (3)
	0x81, 0x06, // INPUT (Data,Var,Rel)

	// Horizontal Scroll
	0x05, 0x0C, //   USAGE_PAGE (Consumer)
	0x0A, 0x38, 0x02, // USAGE (AC Pan)
	0x15, 0x81, //   LOGICAL_MINIMUM (-127)
	0x25, 0x7f, //   LOGICAL_MAXIMUM (127)
	0x75, 0x08, //   REPORT_SIZE (8)
	0x95, 0x01, //   REPORT_COUNT (1)
	0x81, 0x06, //   INPUT (Data,Var,Rel)

	// End
	0xc0, //       End Collection (Physical)
	0xc0, //       End Collection
}

func (u *UsbGadget) relMouseWriteHidFile(data []byte) (sent bool, err error) {
	if u.relMouseHidFile == nil {
		path, err := u.hidDevicePath("relative_mouse")
		if err != nil {
			return false, err
		}
		u.relMouseHidFile, err = u.openWithTimeout(path, os.O_RDWR, 0666, 3*time.Second)
		if err != nil {
			return false, fmt.Errorf("failed to open %s: %w", path, err)
		}
	}

	n, err := u.writeWithTimeout(u.relMouseHidFile, data)
	if err != nil {
		u.logWithSuppression("relMouseWriteHidFile", 100, u.log, err, "failed to write to the relative mouse")
		u.relMouseHidFile.Close()
		u.relMouseHidFile = nil
		return false, err
	}
	u.resetLogSuppressionCounter("relMouseWriteHidFile")
	return n == len(data), nil
}

func (u *UsbGadget) relMouseSendLocked(report []byte) error {
	sent, err := u.relMouseWriteHidFile(report)
	if sent {
		u.relMousePressed = report[0] != 0
	}
	return err
}

func (u *UsbGadget) RelMouseReport(mx int8, my int8, buttons uint8) error {
	u.hidLifecycle.RLock()
	defer u.hidLifecycle.RUnlock()

	if !u.enabledDevices.RelativeMouse {
		return nil
	}
	if err := u.dropAbsMouseButtons(); err != nil {
		return err
	}

	u.relMouseLock.Lock()
	defer u.relMouseLock.Unlock()

	err := u.relMouseSendLocked([]byte{
		buttons,  // Buttons
		byte(mx), // X
		byte(my), // Y
		0,        // Wheel
		0,        // AC Pan (Horizontal Scroll)
	})
	if err != nil {
		return err
	}

	u.relMouseButtons = buttons
	u.resetUserInputTime()
	return nil
}

func (u *UsbGadget) releaseRelMouseButtons() error {
	u.hidLifecycle.RLock()
	defer u.hidLifecycle.RUnlock()

	return u.dropRelMouseButtons()
}

func (u *UsbGadget) dropRelMouseButtons() error {
	if !u.enabledDevices.RelativeMouse {
		return nil
	}

	u.relMouseLock.Lock()
	defer u.relMouseLock.Unlock()

	if !u.relMousePressed {
		return nil
	}
	if err := u.relMouseSendLocked([]byte{0, 0, 0, 0, 0}); err != nil {
		return err
	}
	u.relMouseButtons = 0
	return nil
}

func (u *UsbGadget) ReleaseMouseButtons() error {
	return errors.Join(u.releaseAbsMouseButtons(), u.releaseRelMouseButtons())
}

func (u *UsbGadget) RelMouseWheelReport(wheelY int8, wheelX int8) error {
	u.hidLifecycle.RLock()
	defer u.hidLifecycle.RUnlock()

	if !u.enabledDevices.RelativeMouse {
		return nil
	}

	u.relMouseLock.Lock()
	defer u.relMouseLock.Unlock()

	if wheelY == 0 && wheelX == 0 {
		return nil
	}

	err := u.relMouseSendLocked([]byte{
		u.relMouseButtons, // Preserve held buttons while scrolling
		0,                 // X
		0,                 // Y
		byte(wheelY),      // Wheel (signed)
		byte(wheelX),      // AC Pan (signed)
	})

	u.resetUserInputTime()
	return err
}
