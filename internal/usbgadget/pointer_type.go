package usbgadget

type PointerType string

const (
	PointerMouse PointerType = "mouse"
	PointerPen   PointerType = "pen"
	PointerTouch PointerType = "touch"
)

func (t PointerType) Valid() bool {
	return t == PointerMouse || t == PointerPen || t == PointerTouch
}

var penReportDesc = []byte{
	0x05, 0x0d, // Usage Page (Digitizers)
	0x09, 0x02, // Usage (Pen)
	0xa1, 0x01, // Collection (Application)
	0x85, 0x01, //   Report ID (1)
	0x09, 0x20, //   Usage (Stylus)
	0xa1, 0x00, //   Collection (Physical)
	0x09, 0x42, //     Usage (Tip Switch)
	0x09, 0x44, //     Usage (Barrel Switch)
	0x09, 0x32, //     Usage (In Range)
	0x15, 0x00, //     Logical Minimum (0)
	0x25, 0x01, //     Logical Maximum (1)
	0x75, 0x01, //     Report Size (1)
	0x95, 0x03, //     Report Count (3)
	0x81, 0x02, //     Input (Data, Var, Abs)
	0x95, 0x05, //     Report Count (5)
	0x81, 0x03, //     Input (Cnst, Var, Abs)
	0x05, 0x01, //     Usage Page (Generic Desktop)
	0x09, 0x30, //     Usage (X)
	0x09, 0x31, //     Usage (Y)
	0x26, 0xff, 0x7f, //     Logical Maximum (32767)
	0x35, 0x00, //     Physical Minimum (0)
	0x46, 0xb8, 0x0b, //     Physical Maximum (3000)
	0x65, 0x11, //     Unit (Centimeter)
	0x55, 0x0e, //     Unit Exponent (-2)
	0x75, 0x10, //     Report Size (16)
	0x95, 0x02, //     Report Count (2)
	0x81, 0x02, //     Input (Data, Var, Abs)
	0x05, 0x0d, //     Usage Page (Digitizers)
	0x09, 0x30, //     Usage (Tip Pressure)
	0x26, 0xff, 0x03, //     Logical Maximum (1023)
	0x45, 0x00, //     Physical Maximum (reset)
	0x65, 0x00, //     Unit (None)
	0x55, 0x00, //     Unit Exponent (0)
	0x95, 0x01, //     Report Count (1)
	0x81, 0x02, //     Input (Data, Var, Abs)
	0xc0, //   End Collection
	0xc0, // End Collection
}

var touchReportDesc = []byte{
	0x05, 0x0d, // Usage Page (Digitizers)
	0x09, 0x04, // Usage (Touch Screen)
	0xa1, 0x01, // Collection (Application)
	0x85, 0x01, //   Report ID (1)
	0x09, 0x22, //   Usage (Finger)
	0xa1, 0x02, //   Collection (Logical)
	0x09, 0x42, //     Usage (Tip Switch)
	0x15, 0x00, //     Logical Minimum (0)
	0x25, 0x01, //     Logical Maximum (1)
	0x75, 0x01, //     Report Size (1)
	0x95, 0x01, //     Report Count (1)
	0x81, 0x02, //     Input (Data, Var, Abs)
	0x95, 0x07, //     Report Count (7)
	0x81, 0x03, //     Input (Cnst, Var, Abs)
	0x09, 0x51, //     Usage (Contact Identifier)
	0x75, 0x08, //     Report Size (8)
	0x95, 0x01, //     Report Count (1)
	0x81, 0x02, //     Input (Data, Var, Abs)
	0x05, 0x01, //     Usage Page (Generic Desktop)
	0x09, 0x30, //     Usage (X)
	0x09, 0x31, //     Usage (Y)
	0x26, 0xff, 0x7f, //     Logical Maximum (32767)
	0x35, 0x00, //     Physical Minimum (0)
	0x46, 0xb8, 0x0b, //     Physical Maximum (3000)
	0x65, 0x11, //     Unit (Centimeter)
	0x55, 0x0e, //     Unit Exponent (-2)
	0x75, 0x10, //     Report Size (16)
	0x95, 0x02, //     Report Count (2)
	0x81, 0x02, //     Input (Data, Var, Abs)
	0xc0,       //   End Collection
	0x05, 0x0d, //   Usage Page (Digitizers)
	0x09, 0x54, //   Usage (Contact Count)
	0x25, 0x01, //   Logical Maximum (1)
	0x45, 0x00, //   Physical Maximum (reset)
	0x65, 0x00, //   Unit (None)
	0x55, 0x00, //   Unit Exponent (0)
	0x75, 0x08, //   Report Size (8)
	0x95, 0x01, //   Report Count (1)
	0x81, 0x02, //   Input (Data, Var, Abs)
	// f_hid answers GET_REPORT with zeros. Linux then takes the contact limit
	// from the logical maximum of this feature.
	0x85, 0x03, //   Report ID (3)
	0x09, 0x55, //   Usage (Contact Count Maximum)
	0xb1, 0x02, //   Feature (Data, Var, Abs)
	0xc0, // End Collection
}

const (
	mouseButtonLeft  = 1 << 0
	mouseButtonRight = 1 << 1

	penTip         = 1 << 0
	penBarrel      = 1 << 1
	penInRange     = 1 << 2
	penPressureMax = 1023
)

// ActivePointerType is the type of the last gadget configuration that succeeded.
func (u *UsbGadget) ActivePointerType() PointerType {
	u.hidLifecycle.RLock()
	defer u.hidLifecycle.RUnlock()
	return u.pointerType
}

func (u *UsbGadget) configurePointerItem() PointerType {
	pointerType := u.enabledDevices.PointerType
	if !pointerType.Valid() {
		pointerType = PointerMouse
	}
	item, ok := u.configMap["absolute_mouse"]
	if !ok {
		return pointerType
	}
	switch pointerType {
	case PointerPen:
		item.reportDesc = penReportDesc
		item.attrs["protocol"], item.attrs["report_length"] = "0", "8"
	case PointerTouch:
		item.reportDesc = touchReportDesc
		item.attrs["protocol"], item.attrs["report_length"] = "0", "8"
	default:
		item.reportDesc = absoluteMouseCombinedReportDesc
		item.attrs["protocol"], item.attrs["report_length"] = "2", "6"
	}
	u.configMap["absolute_mouse"] = item
	return pointerType
}

// encodePointer also reports whether the host still holds the pointer after
// this report: a button, a finger, or a pen in range.
func encodePointer(t PointerType, x, y int, buttons uint8, inRange bool) (report []byte, held bool) {
	xl, xh, yl, yh := byte(x), byte(x>>8), byte(y), byte(y>>8)
	switch t {
	case PointerPen:
		// Windows takes a tap with the barrel switch held as a right click,
		// and the barrel switch alone as nothing.
		var switches byte
		pressure := 0
		if buttons&mouseButtonRight != 0 {
			switches |= penBarrel
		}
		if buttons&(mouseButtonLeft|mouseButtonRight) != 0 {
			switches |= penTip
			pressure = penPressureMax
		}
		if inRange {
			switches |= penInRange
		}
		return []byte{1, switches, xl, xh, yl, yh, byte(pressure), byte(pressure >> 8)}, inRange
	case PointerTouch:
		tip := buttons & mouseButtonLeft
		return []byte{1, tip, 0, xl, xh, yl, yh, 1}, tip != 0
	default:
		return []byte{1, buttons, xl, xh, yl, yh}, buttons != 0
	}
}
