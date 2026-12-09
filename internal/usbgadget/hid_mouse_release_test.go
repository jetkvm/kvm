package usbgadget

import (
	"bytes"
	"io"
	"os"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

func mouseReleaseGadget(t *testing.T, devices Devices) (*UsbGadget, *os.File, *os.File) {
	t.Helper()
	absR, absW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	relR, relW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, f := range []*os.File{absR, absW, relR, relW} {
			_ = f.Close()
		}
	})
	logger := zerolog.Nop()
	return &UsbGadget{
		log:                   &logger,
		logSuppressionCounter: make(map[string]int),
		enabledDevices:        devices,
		absMouseHidFile:       absW,
		relMouseHidFile:       relW,
	}, absR, relR
}

func readReport(t *testing.T, r *os.File, n int) []byte {
	t.Helper()
	if err := r.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, n)
	if _, err := io.ReadFull(r, got); err != nil {
		t.Fatal(err)
	}
	return got
}

func expectReport(t *testing.T, r *os.File, want []byte) {
	t.Helper()
	if got := readReport(t, r, len(want)); !bytes.Equal(got, want) {
		t.Fatalf("report = %v, want %v", got, want)
	}
}

func expectReports(t *testing.T, r *os.File, want ...[]byte) {
	t.Helper()
	for _, w := range want {
		expectReport(t, r, w)
	}
	expectNoReport(t, r)
}

func expectNoReport(t *testing.T, r *os.File) {
	t.Helper()
	if err := r.SetReadDeadline(time.Now().Add(20 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 16)
	if n, err := r.Read(buf); !os.IsTimeout(err) {
		t.Fatalf("unexpected report %v (err %v)", buf[:n], err)
	}
}

func position(left byte, x, y int) []byte {
	return []byte{1, left | 0x02, byte(x), byte(x >> 8), byte(y), byte(y >> 8)}
}

func TestAbsoluteMouseSendsTheLeftButtonWithThePosition(t *testing.T) {
	u, absR, relR := mouseReleaseGadget(t, Devices{AbsoluteMouse: true})
	if err := u.AbsMouseReport(0x1234, 0x0567, 1); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, []byte{1, 0x03, 0x34, 0x12, 0x67, 0x05})

	for _, p := range []struct{ x, y int }{{300, 400}, {500, 600}} {
		if err := u.AbsMouseReport(p.x, p.y, 1); err != nil {
			t.Fatal(err)
		}
		expectReports(t, absR, position(1, p.x, p.y))
	}

	if err := u.AbsMouseReport(500, 600, 0); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, position(0, 500, 600))
	expectNoReport(t, relR)
}

func TestAbsoluteMouseSendsTheOtherButtonsInTheRelativeReportAfterThePosition(t *testing.T) {
	u, absR, _ := mouseReleaseGadget(t, Devices{AbsoluteMouse: true})
	steps := []struct {
		x, y    int
		buttons uint8
		want    [][]byte
	}{
		{10, 20, 2, [][]byte{position(0, 10, 20), {3, 2, 0, 0}}},
		{30, 40, 2, [][]byte{position(0, 30, 40)}},
		{30, 40, 3, [][]byte{position(1, 30, 40)}},
		{50, 60, 0x1f, [][]byte{position(1, 50, 60), {3, 0x1e, 0, 0}}},
		{50, 60, 0xe1, [][]byte{position(1, 50, 60), {3, 0, 0, 0}}},
		{70, 80, 0, [][]byte{position(0, 70, 80)}},
	}
	for _, s := range steps {
		if err := u.AbsMouseReport(s.x, s.y, s.buttons); err != nil {
			t.Fatal(err)
		}
		expectReports(t, absR, s.want...)
	}
}

func TestPointerLockMovesTheLeftButtonBetweenReports(t *testing.T) {
	u, absR, relR := mouseReleaseGadget(t, Devices{AbsoluteMouse: true})
	if err := u.AbsMouseReport(100, 200, 3); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, position(1, 100, 200), []byte{3, 2, 0, 0})

	if err := u.RelMouseReport(5, 6, 3); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, position(0, 100, 200), []byte{3, 3, 5, 6})

	if err := u.RelMouseReport(-1, 0, 3); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, []byte{3, 3, 0xff, 0})

	if err := u.AbsMouseReport(300, 400, 3); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, []byte{3, 2, 0, 0}, position(1, 300, 400))

	if err := u.RelMouseReport(0, 0, 0); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, position(0, 300, 400), []byte{3, 0, 0, 0})

	if err := u.AbsMouseReport(300, 400, 0); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, position(0, 300, 400))
	expectNoReport(t, relR)
}

func TestAbsoluteInputAfterPointerLockReleasesButtonsBeforeItMoves(t *testing.T) {
	u, absR, _ := mouseReleaseGadget(t, Devices{AbsoluteMouse: true})
	if err := u.RelMouseReport(1, 1, 6); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, []byte{3, 6, 1, 1})

	// The right button stays down, so only the middle button is released
	// before the pointer goes to the absolute position.
	if err := u.AbsMouseReport(300, 400, 2); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, []byte{3, 2, 0, 0}, position(0, 300, 400))

	// In absolute mode, a release goes after the position.
	if err := u.AbsMouseReport(500, 600, 0); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, position(0, 500, 600), []byte{3, 0, 0, 0})
}

func TestRelativeReportOnAbsoluteMouse(t *testing.T) {
	u, absR, relR := mouseReleaseGadget(t, Devices{AbsoluteMouse: true})
	if err := u.RelMouseReport(-3, 4, 0xe2); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, []byte{3, 2, 0xfd, 4})
	expectNoReport(t, relR)
}

func TestRelativeReportWithoutMouseSendsNothing(t *testing.T) {
	u, absR, relR := mouseReleaseGadget(t, Devices{})
	if err := u.RelMouseReport(-3, 4, 2); err != nil {
		t.Fatal(err)
	}
	expectNoReport(t, absR)
	expectNoReport(t, relR)
}

func TestReleaseMouseButtonsSendsNothingWhenNoButtonIsDown(t *testing.T) {
	t.Run("absolute", func(t *testing.T) {
		u, absR, relR := mouseReleaseGadget(t, Devices{AbsoluteMouse: true})
		if err := u.AbsMouseReport(100, 200, 0); err != nil {
			t.Fatal(err)
		}
		expectReports(t, absR, position(0, 100, 200))

		if err := u.ReleaseMouseButtons(); err != nil {
			t.Fatal(err)
		}
		expectNoReport(t, absR)
		expectNoReport(t, relR)
	})
	t.Run("relative", func(t *testing.T) {
		u, absR, relR := mouseReleaseGadget(t, Devices{RelativeMouse: true})
		if err := u.RelMouseReport(5, 5, 0); err != nil {
			t.Fatal(err)
		}
		expectReports(t, relR, []byte{0, 5, 5, 0, 0})

		if err := u.ReleaseMouseButtons(); err != nil {
			t.Fatal(err)
		}
		expectNoReport(t, absR)
		expectNoReport(t, relR)
	})
}

func TestReleaseMouseButtonsReleasesHeldButtons(t *testing.T) {
	t.Run("absolute", func(t *testing.T) {
		u, absR, relR := mouseReleaseGadget(t, Devices{AbsoluteMouse: true})
		if err := u.AbsMouseReport(100, 200, 5); err != nil {
			t.Fatal(err)
		}
		expectReports(t, absR, position(1, 100, 200), []byte{3, 4, 0, 0})

		if err := u.ReleaseMouseButtons(); err != nil {
			t.Fatal(err)
		}
		expectReports(t, absR, position(0, 100, 200), []byte{3, 0, 0, 0})
		expectNoReport(t, relR)

		if err := u.ReleaseMouseButtons(); err != nil {
			t.Fatal(err)
		}
		expectNoReport(t, absR)

		if err := u.AbsMouseReport(100, 200, 0); err != nil {
			t.Fatal(err)
		}
		expectReports(t, absR, position(0, 100, 200))
	})
	t.Run("pointer lock", func(t *testing.T) {
		u, absR, relR := mouseReleaseGadget(t, Devices{AbsoluteMouse: true})
		if err := u.RelMouseReport(0, 0, 4); err != nil {
			t.Fatal(err)
		}
		expectReports(t, absR, []byte{3, 4, 0, 0})

		if err := u.ReleaseMouseButtons(); err != nil {
			t.Fatal(err)
		}
		expectReports(t, absR, []byte{3, 0, 0, 0})
		expectNoReport(t, relR)
	})
	t.Run("relative", func(t *testing.T) {
		u, absR, relR := mouseReleaseGadget(t, Devices{RelativeMouse: true})
		if err := u.RelMouseReport(-3, 4, 2); err != nil {
			t.Fatal(err)
		}
		expectReports(t, relR, []byte{2, 0xfd, 4, 0, 0})

		if err := u.ReleaseMouseButtons(); err != nil {
			t.Fatal(err)
		}
		expectReports(t, relR, []byte{0, 0, 0, 0, 0})
		expectNoReport(t, absR)

		if err := u.ReleaseMouseButtons(); err != nil {
			t.Fatal(err)
		}
		expectNoReport(t, relR)
	})
}

func TestAbsoluteLeftButtonIsRecordedForAdoption(t *testing.T) {
	u, absR, _ := mouseReleaseGadget(t, Devices{AbsoluteMouse: true})
	updateHidHandover(func(h *hidHandover) { *h = hidHandover{} })

	if err := u.AbsMouseReport(700, 800, 2); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, position(0, 700, 800), []byte{3, 2, 0, 0})
	if h, _ := loadHidHandover(); h.AbsPressed {
		t.Fatalf("handover = %+v after a right button press, want no left press", h)
	}

	if err := u.AbsMouseReport(700, 800, 1); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, position(1, 700, 800), []byte{3, 0, 0, 0})
	if h, _ := loadHidHandover(); !h.AbsPressed || h.AbsX != 700 || h.AbsY != 800 {
		t.Fatalf("handover = %+v, want the left press at 700,800", h)
	}

	if err := u.AbsMouseReport(900, 1000, 1); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, position(1, 900, 1000))
	if h, _ := loadHidHandover(); h.AbsX != 700 || h.AbsY != 800 {
		t.Fatalf("handover = %+v, want the press position 700,800 kept while dragging", h)
	}

	if err := u.ReleaseMouseButtons(); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, position(0, 900, 1000))
	if h, _ := loadHidHandover(); h.AbsPressed {
		t.Fatalf("handover = %+v after the release, want no press", h)
	}
}

func TestAdoptionReleasesInheritedMouseButtons(t *testing.T) {
	cases := []struct {
		name    string
		devices Devices
		handed  hidHandover
		wantAbs [][]byte
		wantRel [][]byte
	}{
		{
			name:    "absolute mouse without a left press",
			devices: Devices{AbsoluteMouse: true},
			wantAbs: [][]byte{{3, 0, 0, 0}},
		},
		{
			name:    "absolute mouse with a left press",
			devices: Devices{AbsoluteMouse: true},
			handed:  hidHandover{AbsPressed: true, AbsX: 1000, AbsY: 2000},
			wantAbs: [][]byte{{3, 0, 0, 0}, position(0, 1000, 2000)},
		},
		{
			name:    "relative mouse",
			devices: Devices{RelativeMouse: true},
			wantRel: [][]byte{{0, 0, 0, 0, 0}},
		},
		{
			name:    "both mice with a left press",
			devices: Devices{AbsoluteMouse: true, RelativeMouse: true},
			handed:  hidHandover{AbsPressed: true, AbsX: 5, AbsY: 6},
			wantAbs: [][]byte{{3, 0, 0, 0}, position(0, 5, 6)},
			wantRel: [][]byte{{0, 0, 0, 0, 0}},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			u, absR, relR := mouseReleaseGadget(t, c.devices)
			updateHidHandover(func(h *hidHandover) { *h = c.handed })

			u.adoptLiveGadget()
			expectReports(t, absR, c.wantAbs...)
			expectReports(t, relR, c.wantRel...)
			if h, _ := loadHidHandover(); h.AbsPressed {
				t.Fatalf("handover = %+v after adoption, want no press", h)
			}

			u.adoptLiveGadget()
			expectReports(t, absR, c.wantAbs[:min(len(c.wantAbs), 1)]...)
			expectReports(t, relR, c.wantRel...)
		})
	}
}

func TestAdoptionKeepsTheJigglerOnTheAbsoluteReport(t *testing.T) {
	u, absR, _ := mouseReleaseGadget(t, Devices{AbsoluteMouse: true})
	if err := u.RelMouseReport(1, 1, 0); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, []byte{3, 0, 1, 1})
	updateHidHandover(func(h *hidHandover) { *h = hidHandover{} })

	u.adoptLiveGadget()
	expectReports(t, absR, []byte{3, 0, 0, 0})

	if err := u.MoveMouse(1, 0); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, position(0, 32, 0))
}

// stallAbsMouse fills the pipe of the absolute mouse, so that a write times
// out as it does when the computer does not read. The returned function
// empties the pipe.
func stallAbsMouse(t *testing.T, u *UsbGadget, r *os.File) (resume func()) {
	t.Helper()
	w := u.absMouseHidFile
	if err := w.SetWriteDeadline(time.Now().Add(50 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(make([]byte, 4<<20)); !os.IsTimeout(err) {
		t.Fatalf("the pipe did not fill: %v", err)
	}
	return func() {
		t.Helper()
		buf := make([]byte, 64<<10)
		for {
			if err := r.SetReadDeadline(time.Now().Add(20 * time.Millisecond)); err != nil {
				t.Fatal(err)
			}
			if _, err := r.Read(buf); os.IsTimeout(err) {
				return
			} else if err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestAbsoluteMouseSendsAgainTheButtonsThatTheComputerDidNotTake(t *testing.T) {
	u, absR, _ := mouseReleaseGadget(t, Devices{AbsoluteMouse: true})

	resume := stallAbsMouse(t, u, absR)
	if err := u.AbsMouseReport(10, 20, 2); err != nil {
		t.Fatal(err)
	}
	resume()
	if err := u.AbsMouseReport(10, 20, 2); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, position(0, 10, 20), []byte{3, 2, 0, 0})

	resume = stallAbsMouse(t, u, absR)
	if err := u.AbsMouseReport(10, 20, 0); err != nil {
		t.Fatal(err)
	}
	resume()
	if err := u.AbsMouseReport(30, 40, 0); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, position(0, 30, 40), []byte{3, 0, 0, 0})
}

func TestReleaseMouseButtonsSendsAgainAReleaseThatTheComputerDidNotTake(t *testing.T) {
	u, absR, _ := mouseReleaseGadget(t, Devices{AbsoluteMouse: true})
	if err := u.AbsMouseReport(10, 20, 2); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, position(0, 10, 20), []byte{3, 2, 0, 0})

	resume := stallAbsMouse(t, u, absR)
	if err := u.ReleaseMouseButtons(); err != nil {
		t.Fatal(err)
	}
	resume()
	if err := u.ReleaseMouseButtons(); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, []byte{3, 0, 0, 0})

	if err := u.ReleaseMouseButtons(); err != nil {
		t.Fatal(err)
	}
	expectNoReport(t, absR)
}

func TestAbsoluteMouseReleasesInheritedButtonsThatAdoptionCouldNotRelease(t *testing.T) {
	u, absR, _ := mouseReleaseGadget(t, Devices{AbsoluteMouse: true})

	resume := stallAbsMouse(t, u, absR)
	if err := u.releaseInheritedMouseButtons(hidHandover{AbsPressed: true, AbsX: 5, AbsY: 6}); err != nil {
		t.Fatal(err)
	}
	resume()
	if err := u.ReleaseMouseButtons(); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, []byte{3, 0, 0, 0}, position(0, 5, 6))
}

func TestAbsoluteInputAfterPointerLockWaitsForTheReleaseThatTheComputerDidNotTake(t *testing.T) {
	u, absR, _ := mouseReleaseGadget(t, Devices{AbsoluteMouse: true})
	if err := u.RelMouseReport(1, 1, 2); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, []byte{3, 2, 1, 1})

	resume := stallAbsMouse(t, u, absR)
	if err := u.AbsMouseReport(300, 400, 0); err != nil {
		t.Fatal(err)
	}
	resume()
	if err := u.AbsMouseReport(300, 400, 0); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, []byte{3, 0, 0, 0}, position(0, 300, 400))
}

func TestAbsoluteInputSendsAPointerLockPressThatDidNotArriveAfterThePosition(t *testing.T) {
	u, absR, _ := mouseReleaseGadget(t, Devices{AbsoluteMouse: true})
	if err := u.RelMouseReport(1, 1, 0); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, []byte{3, 0, 1, 1})

	resume := stallAbsMouse(t, u, absR)
	if err := u.RelMouseReport(0, 0, 2); err != nil {
		t.Fatal(err)
	}
	resume()
	if err := u.AbsMouseReport(300, 400, 2); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, position(0, 300, 400), []byte{3, 2, 0, 0})
}

func TestAbsoluteInputReleasesBeforeItMovesWhenAdoptionCouldNotRelease(t *testing.T) {
	u, absR, _ := mouseReleaseGadget(t, Devices{AbsoluteMouse: true})

	resume := stallAbsMouse(t, u, absR)
	if err := u.releaseInheritedMouseButtons(hidHandover{}); err != nil {
		t.Fatal(err)
	}
	resume()
	if err := u.AbsMouseReport(300, 400, 2); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, []byte{3, 0, 0, 0}, position(0, 300, 400), []byte{3, 2, 0, 0})
}

func TestAbsoluteInputAfterPointerLockWithoutMovementReleasesBeforeItMoves(t *testing.T) {
	u, absR, _ := mouseReleaseGadget(t, Devices{AbsoluteMouse: true})
	if err := u.RelMouseReport(0, 0, 2); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, []byte{3, 2, 0, 0})

	resume := stallAbsMouse(t, u, absR)
	if err := u.RelMouseReport(0, 0, 0); err != nil {
		t.Fatal(err)
	}
	resume()
	if err := u.AbsMouseReport(300, 400, 0); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, []byte{3, 0, 0, 0}, position(0, 300, 400))
}

func TestAbsoluteInputAfterPointerLockStaysFarUntilAPositionArrives(t *testing.T) {
	u, absR, _ := mouseReleaseGadget(t, Devices{AbsoluteMouse: true})
	if err := u.RelMouseReport(1, 1, 2); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, []byte{3, 2, 1, 1})

	// The right button stays down, so no release goes before this position.
	resume := stallAbsMouse(t, u, absR)
	if err := u.AbsMouseReport(300, 400, 2); err != nil {
		t.Fatal(err)
	}
	resume()
	if err := u.AbsMouseReport(500, 600, 0); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, []byte{3, 0, 0, 0}, position(0, 500, 600))
}

func TestAnAbsoluteInputThatWaitsDoesNotMoveThePointerInLaterReports(t *testing.T) {
	waiting := func(t *testing.T) (*UsbGadget, *os.File) {
		u, absR, _ := mouseReleaseGadget(t, Devices{AbsoluteMouse: true})
		updateHidHandover(func(h *hidHandover) { *h = hidHandover{} })
		if err := u.RelMouseReport(1, 1, 2); err != nil {
			t.Fatal(err)
		}
		expectReports(t, absR, []byte{3, 2, 1, 1})

		resume := stallAbsMouse(t, u, absR)
		if err := u.AbsMouseReport(300, 400, 1); err != nil {
			t.Fatal(err)
		}
		resume()
		if h, _ := loadHidHandover(); h.AbsPressed {
			t.Fatalf("handover = %+v, want no press that the computer did not take", h)
		}
		return u, absR
	}
	t.Run("release", func(t *testing.T) {
		u, absR := waiting(t)
		if err := u.ReleaseMouseButtons(); err != nil {
			t.Fatal(err)
		}
		expectReports(t, absR, []byte{3, 0, 0, 0})
	})
	t.Run("pointer lock", func(t *testing.T) {
		u, absR := waiting(t)
		if err := u.RelMouseReport(2, 2, 2); err != nil {
			t.Fatal(err)
		}
		expectReports(t, absR, []byte{3, 2, 2, 2})
	})
}

func TestMoveMouseInPointerLockSendsTheLeftReleaseThatTheComputerDidNotTake(t *testing.T) {
	u, absR, _ := mouseReleaseGadget(t, Devices{AbsoluteMouse: true})
	if err := u.AbsMouseReport(100, 200, 1); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, position(1, 100, 200))

	resume := stallAbsMouse(t, u, absR)
	if err := u.RelMouseReport(5, 6, 0); err != nil {
		t.Fatal(err)
	}
	resume()
	if err := u.MoveMouse(1, 0); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, position(0, 100, 200), []byte{3, 0, 1, 0})

	if err := u.MoveMouse(1, 0); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, []byte{3, 0, 1, 0})
}

func TestPointerLockReleasesBeforeItMovesWhenAdoptionCouldNotRelease(t *testing.T) {
	u, absR, _ := mouseReleaseGadget(t, Devices{AbsoluteMouse: true})

	resume := stallAbsMouse(t, u, absR)
	if err := u.releaseInheritedMouseButtons(hidHandover{AbsPressed: true, AbsX: 5, AbsY: 6}); err != nil {
		t.Fatal(err)
	}
	resume()
	if err := u.RelMouseReport(1, 1, 0); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, []byte{3, 0, 0, 0}, position(0, 5, 6), []byte{3, 0, 1, 1})
}

func TestMoveMouseSendsTheAbsoluteInputThatWaitedForARelease(t *testing.T) {
	u, absR, _ := mouseReleaseGadget(t, Devices{AbsoluteMouse: true})
	if err := u.RelMouseReport(1, 1, 2); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, []byte{3, 2, 1, 1})

	resume := stallAbsMouse(t, u, absR)
	if err := u.AbsMouseReport(300, 400, 5); err != nil {
		t.Fatal(err)
	}
	resume()
	if err := u.MoveMouse(1, 0); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, []byte{3, 0, 0, 0}, position(1, 300+absMouseMoveStep, 400), []byte{3, 4, 0, 0})
}

func TestMoveMouseDoesNotPressAButtonThatAnInputReleased(t *testing.T) {
	u, absR, _ := mouseReleaseGadget(t, Devices{AbsoluteMouse: true})

	resume := stallAbsMouse(t, u, absR)
	if err := u.AbsMouseReport(10, 20, 2); err != nil {
		t.Fatal(err)
	}
	resume()
	if err := u.AbsMouseReport(30, 40, 0); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, position(0, 30, 40))

	if err := u.MoveMouse(1, 0); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, position(0, 30+absMouseMoveStep, 40))
}

func TestMoveMouseSendsAButtonReleaseThatWaitedForItsPosition(t *testing.T) {
	u, absR, _ := mouseReleaseGadget(t, Devices{AbsoluteMouse: true})
	if err := u.AbsMouseReport(10, 20, 2); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, position(0, 10, 20), []byte{3, 2, 0, 0})

	resume := stallAbsMouse(t, u, absR)
	if err := u.AbsMouseReport(10, 20, 0); err != nil {
		t.Fatal(err)
	}
	resume()
	if err := u.MoveMouse(1, 0); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, position(0, 10+absMouseMoveStep, 20), []byte{3, 0, 0, 0})
}

func TestAbsoluteMouseKeepsALeftReleaseThatTheComputerDidNotTake(t *testing.T) {
	u, absR, _ := mouseReleaseGadget(t, Devices{AbsoluteMouse: true})
	updateHidHandover(func(h *hidHandover) { *h = hidHandover{} })
	if err := u.AbsMouseReport(10, 20, 1); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, position(1, 10, 20))

	resume := stallAbsMouse(t, u, absR)
	if err := u.AbsMouseReport(30, 40, 0); err != nil {
		t.Fatal(err)
	}
	resume()
	if h, _ := loadHidHandover(); !h.AbsPressed {
		t.Fatalf("handover = %+v after a release that did not arrive, want the press kept", h)
	}

	// The release is at the position that the computer has, so that it
	// moves nothing.
	if err := u.ReleaseMouseButtons(); err != nil {
		t.Fatal(err)
	}
	expectReports(t, absR, position(0, 10, 20))
	if h, _ := loadHidHandover(); h.AbsPressed {
		t.Fatalf("handover = %+v after the release, want no press", h)
	}

	if err := u.ReleaseMouseButtons(); err != nil {
		t.Fatal(err)
	}
	expectNoReport(t, absR)
}
