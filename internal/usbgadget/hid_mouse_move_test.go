package usbgadget

import "testing"

func TestMoveMouseStepsTheAbsoluteMouseFromItsLastPositionWithHeldButtons(t *testing.T) {
	u, absR, relR := mouseReleaseGadget(t, Devices{AbsoluteMouse: true})
	if err := u.AbsMouseReport(1000, 2000, 3); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, position(1, 1000, 2000), []byte{3, 2, 0, 0})

	if err := u.MoveMouse(2, -3); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, position(1, 1064, 1904))
	if err := u.MoveMouse(-1, 1); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, position(1, 1032, 1936))
	expectNoReport(t, relR)
}

func TestMoveMouseStepsBackAtTheEdge(t *testing.T) {
	u, absR, _ := mouseReleaseGadget(t, Devices{AbsoluteMouse: true})
	if err := u.AbsMouseReport(32757, 5, 0); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, position(0, 32757, 5))

	if err := u.MoveMouse(1, -1); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, position(0, 32725, 37))
}

func TestMoveMouseUsesTheReportOfTheLastPointerInput(t *testing.T) {
	u, absR, _ := mouseReleaseGadget(t, Devices{AbsoluteMouse: true})
	if err := u.AbsMouseReport(1000, 2000, 0); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, position(0, 1000, 2000))

	if err := u.RelMouseReport(5, 6, 1); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, []byte{3, 1, 5, 6})

	if err := u.MoveMouse(1, -1); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, []byte{3, 1, 1, 0xff})

	if err := u.AbsMouseReport(1000, 2000, 0); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, []byte{3, 0, 0, 0}, position(0, 1000, 2000))

	if err := u.MoveMouse(1, 0); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, position(0, 1032, 2000))
}

func TestMoveMouseSendsARelativeReportWithTheHeldButtons(t *testing.T) {
	u, absR, relR := mouseReleaseGadget(t, Devices{RelativeMouse: true})
	if err := u.RelMouseReport(0, 0, 2); err != nil {
		t.Fatal(err)
	}
	expectReports(t, relR, []byte{2, 0, 0, 0, 0})

	if err := u.MoveMouse(3, -4); err != nil {
		t.Fatal(err)
	}
	expectReports(t, relR, []byte{2, 3, 0xfc, 0, 0})
	expectNoReport(t, absR)
}
