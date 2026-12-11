package usbgadget

import "testing"

func TestMoveMouseStepsTheAbsoluteMouseFromItsLastPosition(t *testing.T) {
	u, absR, relR := mouseReleaseGadget(t, Devices{AbsoluteMouse: true})
	if err := u.AbsMouseReport(1000, 2000, 1); err != nil {
		t.Fatal(err)
	}
	expectReport(t, absR, []byte{1, 1, 0xe8, 0x03, 0xd0, 0x07})

	if err := u.MoveMouse(2, -3); err != nil {
		t.Fatal(err)
	}
	expectReport(t, absR, []byte{1, 1, 0x28, 0x04, 0x70, 0x07})
	if err := u.MoveMouse(-1, 1); err != nil {
		t.Fatal(err)
	}
	expectReport(t, absR, []byte{1, 1, 0x08, 0x04, 0x90, 0x07})
	expectNoReport(t, relR)
}

func TestMoveMouseStepsBackAtTheEdge(t *testing.T) {
	u, absR, _ := mouseReleaseGadget(t, Devices{AbsoluteMouse: true})
	if err := u.AbsMouseReport(32757, 5, 0); err != nil {
		t.Fatal(err)
	}
	expectReport(t, absR, []byte{1, 0, 0xf5, 0x7f, 0x05, 0x00})

	if err := u.MoveMouse(1, -1); err != nil {
		t.Fatal(err)
	}
	expectReport(t, absR, []byte{1, 0, 0xd5, 0x7f, 0x25, 0x00})
}

func TestMoveMouseSendsARelativeReportWithTheHeldButtons(t *testing.T) {
	u, absR, relR := mouseReleaseGadget(t, Devices{RelativeMouse: true})
	if err := u.RelMouseReport(0, 0, 2); err != nil {
		t.Fatal(err)
	}
	expectReport(t, relR, []byte{2, 0, 0, 0, 0})

	if err := u.MoveMouse(3, -4); err != nil {
		t.Fatal(err)
	}
	expectReport(t, relR, []byte{2, 3, 0xfc, 0, 0})
	expectNoReport(t, absR)
}

func TestMoveMouseUsesTheRelativeMouseWhenBothAreOn(t *testing.T) {
	u, absR, relR := mouseReleaseGadget(t, Devices{AbsoluteMouse: true, RelativeMouse: true})
	if err := u.AbsMouseReport(1000, 2000, 0); err != nil {
		t.Fatal(err)
	}
	expectReport(t, absR, []byte{1, 0, 0xe8, 0x03, 0xd0, 0x07})

	if err := u.MoveMouse(3, -4); err != nil {
		t.Fatal(err)
	}
	expectReport(t, relR, []byte{0, 3, 0xfc, 0, 0})
	expectNoReport(t, absR)
}
