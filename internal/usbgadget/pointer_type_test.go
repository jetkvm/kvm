package usbgadget

import (
	"strconv"
	"testing"

	"github.com/rs/zerolog"
)

func pointerGadget(t *testing.T, pointerType PointerType) (*UsbGadget, func(want ...byte), func()) {
	t.Helper()
	u, absR, relR := mouseReleaseGadget(t, Devices{AbsoluteMouse: true, RelativeMouse: true})
	u.pointerType = pointerType
	return u, func(want ...byte) { t.Helper(); expectReport(t, absR, want) },
		func() { t.Helper(); expectNoReport(t, absR); expectNoReport(t, relR) }
}

func inputReportBytes(t *testing.T, desc []byte, wantID int) int {
	t.Helper()
	bits, size, count, id := 0, 0, 0, 0
	for i := 0; i < len(desc); {
		length := int(desc[i] & 3)
		if length == 3 {
			length = 4
		}
		value := 0
		for n := range length {
			value |= int(desc[i+1+n]) << (8 * n)
		}
		switch desc[i] &^ 3 {
		case 0x74:
			size = value
		case 0x94:
			count = value
		case 0x84:
			id = value
		case 0x80:
			if id == wantID {
				bits += size * count
			}
		}
		i += 1 + length
	}
	if bits%8 != 0 {
		t.Fatalf("report %d has %d bits", wantID, bits)
	}
	return bits/8 + 1
}

func TestPointerDescriptorMatchesTheReports(t *testing.T) {
	log := zerolog.Nop()
	u := &UsbGadget{log: &log, configMap: deepCopyConfigMap(defaultGadgetConfig)}
	for _, pointerType := range []PointerType{PointerTouch, PointerPen, PointerMouse, ""} {
		u.enabledDevices.PointerType = pointerType
		configured := u.configurePointerItem()
		item := u.configMap["absolute_mouse"]
		length := inputReportBytes(t, item.reportDesc, 1)
		if item.attrs["report_length"] != strconv.Itoa(length) {
			t.Errorf("%q: report_length %s, the descriptor has %d bytes", pointerType, item.attrs["report_length"], length)
		}
		if report, _ := encodePointer(configured, 1, 2, 1, true); len(report) != length {
			t.Errorf("%q: a report of %d bytes, the descriptor has %d", pointerType, len(report), length)
		}
	}
}

func TestPenHoversTapsAndLeavesTheRange(t *testing.T) {
	u, expect, expectNone := pointerGadget(t, PointerPen)
	for _, step := range []struct {
		buttons, switches byte
		pressure          int
	}{{0, 4, 0}, {1, 5, 1023}, {2, 7, 1023}, {0, 4, 0}} {
		if err := u.AbsMouseReport(0x1234, 0x0567, step.buttons); err != nil {
			t.Fatal(err)
		}
		expect(1, step.switches, 0x34, 0x12, 0x67, 0x05, byte(step.pressure), byte(step.pressure>>8))
	}
	if err := u.ReleaseMouseButtons(); err != nil {
		t.Fatal(err)
	}
	expect(1, 0, 0x34, 0x12, 0x67, 0x05, 0, 0)
	if err := u.ReleaseMouseButtons(); err != nil {
		t.Fatal(err)
	}
	expectNone()
}

func TestTouchReportsOnlyAContact(t *testing.T) {
	u, expect, expectNone := pointerGadget(t, PointerTouch)
	send := func(x int, buttons uint8) {
		t.Helper()
		if err := u.AbsMouseReport(x, 5, buttons); err != nil {
			t.Fatal(err)
		}
	}
	send(1, 0)
	send(2, 2)
	expectNone()
	send(3, 1)
	expect(1, 1, 0, 3, 0, 5, 0, 1)
	send(4, 0)
	expect(1, 0, 0, 4, 0, 5, 0, 1)
	send(5, 0)
	expectNone()
}

func TestWheelKeepsAPenContact(t *testing.T) {
	u, absR, relR := mouseReleaseGadget(t, Devices{AbsoluteMouse: true, RelativeMouse: true})
	u.pointerType = PointerPen
	if u.HasAbsoluteWheel() {
		t.Fatal("a pen has no wheel")
	}
	if err := u.AbsMouseReport(1, 2, 1); err != nil {
		t.Fatal(err)
	}
	expectReport(t, absR, []byte{1, 5, 1, 0, 2, 0, 0xff, 3})
	if err := u.RelMouseWheelReport(1, 0); err != nil {
		t.Fatal(err)
	}
	expectReport(t, relR, []byte{0, 0, 0, 1, 0})
	expectNoReport(t, absR)
}
