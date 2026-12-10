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

func expectReport(t *testing.T, r *os.File, want []byte) {
	t.Helper()
	if err := r.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, len(want))
	if _, err := io.ReadFull(r, got); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("report = %v, want %v", got, want)
	}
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

func TestReleaseMouseButtonsSendsNothingWhenNoButtonIsDown(t *testing.T) {
	t.Run("absolute", func(t *testing.T) {
		u, absR, relR := mouseReleaseGadget(t, Devices{AbsoluteMouse: true})
		if err := u.AbsMouseReport(100, 200, 0); err != nil {
			t.Fatal(err)
		}
		expectReport(t, absR, []byte{1, 0, 100, 0, 200, 0})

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
		expectReport(t, relR, []byte{0, 5, 5, 0, 0})

		if err := u.ReleaseMouseButtons(); err != nil {
			t.Fatal(err)
		}
		expectNoReport(t, absR)
		expectNoReport(t, relR)
	})
}

func TestReleaseMouseButtonsReleasesHeldButtonsAtLastPosition(t *testing.T) {
	t.Run("absolute", func(t *testing.T) {
		u, absR, relR := mouseReleaseGadget(t, Devices{AbsoluteMouse: true})
		if err := u.AbsMouseReport(100, 200, 1); err != nil {
			t.Fatal(err)
		}
		expectReport(t, absR, []byte{1, 1, 100, 0, 200, 0})
		if err := u.AbsMouseReport(0x1234, 0x0567, 1); err != nil {
			t.Fatal(err)
		}
		expectReport(t, absR, []byte{1, 1, 0x34, 0x12, 0x67, 0x05})

		if err := u.ReleaseMouseButtons(); err != nil {
			t.Fatal(err)
		}
		expectReport(t, absR, []byte{1, 0, 0x34, 0x12, 0x67, 0x05})
		expectNoReport(t, relR)

		if err := u.ReleaseMouseButtons(); err != nil {
			t.Fatal(err)
		}
		expectNoReport(t, absR)
	})
	t.Run("relative", func(t *testing.T) {
		u, absR, relR := mouseReleaseGadget(t, Devices{RelativeMouse: true})
		if err := u.RelMouseReport(-3, 4, 2); err != nil {
			t.Fatal(err)
		}
		expectReport(t, relR, []byte{2, 0xfd, 4, 0, 0})

		if err := u.ReleaseMouseButtons(); err != nil {
			t.Fatal(err)
		}
		expectReport(t, relR, []byte{0, 0, 0, 0, 0})
		expectNoReport(t, absR)

		if err := u.ReleaseMouseButtons(); err != nil {
			t.Fatal(err)
		}
		expectNoReport(t, relR)
	})
}

func TestInputOnOneMouseReleasesTheButtonsOfTheOther(t *testing.T) {
	t.Run("relative after absolute", func(t *testing.T) {
		u, absR, relR := mouseReleaseGadget(t, Devices{AbsoluteMouse: true, RelativeMouse: true})
		if err := u.AbsMouseReport(100, 200, 1); err != nil {
			t.Fatal(err)
		}
		expectReport(t, absR, []byte{1, 1, 100, 0, 200, 0})

		if err := u.RelMouseReport(5, -5, 0); err != nil {
			t.Fatal(err)
		}
		expectReport(t, absR, []byte{1, 0, 100, 0, 200, 0})
		expectReport(t, relR, []byte{0, 5, 0xfb, 0, 0})

		if err := u.RelMouseReport(1, 1, 0); err != nil {
			t.Fatal(err)
		}
		expectReport(t, relR, []byte{0, 1, 1, 0, 0})
		expectNoReport(t, absR)
	})
	t.Run("absolute after relative", func(t *testing.T) {
		u, absR, relR := mouseReleaseGadget(t, Devices{AbsoluteMouse: true, RelativeMouse: true})
		if err := u.RelMouseReport(0, 0, 2); err != nil {
			t.Fatal(err)
		}
		expectReport(t, relR, []byte{2, 0, 0, 0, 0})

		if err := u.AbsMouseReport(100, 200, 0); err != nil {
			t.Fatal(err)
		}
		expectReport(t, relR, []byte{0, 0, 0, 0, 0})
		expectReport(t, absR, []byte{1, 0, 100, 0, 200, 0})

		if err := u.AbsMouseReport(101, 200, 0); err != nil {
			t.Fatal(err)
		}
		expectReport(t, absR, []byte{1, 0, 101, 0, 200, 0})
		expectNoReport(t, relR)
	})
}

func TestInputForAMouseThatIsOffSendsNothing(t *testing.T) {
	u, absR, relR := mouseReleaseGadget(t, Devices{AbsoluteMouse: true})
	if err := u.RelMouseReport(5, 5, 1); err != nil {
		t.Fatal(err)
	}
	expectNoReport(t, absR)
	expectNoReport(t, relR)

	u, absR, relR = mouseReleaseGadget(t, Devices{RelativeMouse: true})
	if err := u.AbsMouseReport(100, 200, 1); err != nil {
		t.Fatal(err)
	}
	expectNoReport(t, absR)
	expectNoReport(t, relR)
}

func TestAdoptionReleasesAnAbsolutePressOfThePreviousProcess(t *testing.T) {
	updateHidHandover(func(h *hidHandover) { *h = hidHandover{} })
	u, absR, _ := mouseReleaseGadget(t, Devices{AbsoluteMouse: true})
	if err := u.AbsMouseReport(700, 800, 1); err != nil {
		t.Fatal(err)
	}
	expectReport(t, absR, []byte{1, 1, 0xbc, 0x02, 0x20, 0x03})
	if err := u.AbsMouseReport(900, 1000, 1); err != nil {
		t.Fatal(err)
	}
	expectReport(t, absR, []byte{1, 1, 0x84, 0x03, 0xe8, 0x03})
	if h, _ := loadHidHandover(); !h.AbsPressed || h.AbsX != 700 || h.AbsY != 800 {
		t.Fatalf("handover = %+v, want the press at 700,800", h)
	}

	next, nextR, _ := mouseReleaseGadget(t, Devices{AbsoluteMouse: true})
	next.adoptLiveGadget()
	expectReport(t, nextR, []byte{1, 0, 0xbc, 0x02, 0x20, 0x03})
	expectNoReport(t, nextR)
	if h, _ := loadHidHandover(); h.AbsPressed {
		t.Fatalf("handover = %+v after adoption, want no press", h)
	}

	next.adoptLiveGadget()
	expectNoReport(t, nextR)
}

func TestAReleaseThatTheComputerDoesNotTakeIsSentAgain(t *testing.T) {
	t.Run("absolute", func(t *testing.T) {
		u, absR, relR := mouseReleaseGadget(t, Devices{AbsoluteMouse: true, RelativeMouse: true})
		if err := u.AbsMouseReport(100, 200, 1); err != nil {
			t.Fatal(err)
		}
		expectReport(t, absR, []byte{1, 1, 100, 0, 200, 0})

		fillPipeBuffer(t, u.absMouseHidFile)
		if err := u.AbsMouseReport(100, 200, 0); err != nil {
			t.Fatal(err)
		}
		drainPipe(t, absR)

		if err := u.RelMouseReport(5, 5, 0); err != nil {
			t.Fatal(err)
		}
		expectReport(t, absR, []byte{1, 0, 100, 0, 200, 0})
		expectReport(t, relR, []byte{0, 5, 5, 0, 0})
	})
	t.Run("relative", func(t *testing.T) {
		u, absR, relR := mouseReleaseGadget(t, Devices{AbsoluteMouse: true, RelativeMouse: true})
		if err := u.RelMouseReport(0, 0, 2); err != nil {
			t.Fatal(err)
		}
		expectReport(t, relR, []byte{2, 0, 0, 0, 0})

		fillPipeBuffer(t, u.relMouseHidFile)
		if err := u.RelMouseReport(0, 0, 0); err != nil {
			t.Fatal(err)
		}
		drainPipe(t, relR)

		if err := u.AbsMouseReport(100, 200, 0); err != nil {
			t.Fatal(err)
		}
		expectReport(t, relR, []byte{0, 0, 0, 0, 0})
		expectReport(t, absR, []byte{1, 0, 100, 0, 200, 0})
	})
}

func TestAnAdoptionReleaseThatTheComputerDoesNotTakeIsSentAgain(t *testing.T) {
	updateHidHandover(func(h *hidHandover) { *h = hidHandover{AbsPressed: true, AbsX: 700, AbsY: 800} })
	u, absR, _ := mouseReleaseGadget(t, Devices{AbsoluteMouse: true})

	fillPipeBuffer(t, u.absMouseHidFile)
	u.adoptLiveGadget()
	drainPipe(t, absR)
	if h, _ := loadHidHandover(); !h.AbsPressed {
		t.Fatalf("handover = %+v, want the press kept", h)
	}

	if err := u.ReleaseMouseButtons(); err != nil {
		t.Fatal(err)
	}
	expectReport(t, absR, []byte{1, 0, 0xbc, 0x02, 0x20, 0x03})
	if h, _ := loadHidHandover(); h.AbsPressed {
		t.Fatalf("handover = %+v after the release, want no press", h)
	}
}

func TestAnAdoptionReleaseOfTheRelativeMouseThatTheComputerDoesNotTakeIsSentAgain(t *testing.T) {
	updateHidHandover(func(h *hidHandover) { *h = hidHandover{} })
	u, absR, relR := mouseReleaseGadget(t, Devices{AbsoluteMouse: true, RelativeMouse: true})

	fillPipeBuffer(t, u.relMouseHidFile)
	u.adoptLiveGadget()
	drainPipe(t, relR)

	if err := u.AbsMouseReport(100, 200, 0); err != nil {
		t.Fatal(err)
	}
	expectReport(t, relR, []byte{0, 0, 0, 0, 0})
	expectReport(t, absR, []byte{1, 0, 100, 0, 200, 0})
}

func TestAMoveAfterTheReleaseOfAPressThatTheComputerDidNotTakeHoldsNoButton(t *testing.T) {
	t.Run("absolute", func(t *testing.T) {
		u, absR, _ := mouseReleaseGadget(t, Devices{AbsoluteMouse: true})
		fillPipeBuffer(t, u.absMouseHidFile)
		if err := u.AbsMouseReport(100, 200, 1); err != nil {
			t.Fatal(err)
		}
		drainPipe(t, absR)

		if err := u.ReleaseMouseButtons(); err != nil {
			t.Fatal(err)
		}
		expectNoReport(t, absR)
		if err := u.MoveMouse(1, 0); err != nil {
			t.Fatal(err)
		}
		expectReport(t, absR, []byte{1, 0, 100 + absMouseMoveStep, 0, 200, 0})
	})
	t.Run("relative", func(t *testing.T) {
		u, _, relR := mouseReleaseGadget(t, Devices{RelativeMouse: true})
		fillPipeBuffer(t, u.relMouseHidFile)
		if err := u.RelMouseReport(0, 0, 2); err != nil {
			t.Fatal(err)
		}
		drainPipe(t, relR)

		if err := u.ReleaseMouseButtons(); err != nil {
			t.Fatal(err)
		}
		expectNoReport(t, relR)
		if err := u.MoveMouse(1, 0); err != nil {
			t.Fatal(err)
		}
		expectReport(t, relR, []byte{0, 1, 0, 0, 0})
	})
}

func TestAMoveAfterAReleaseThatTheComputerDidNotTakeHoldsNoButton(t *testing.T) {
	t.Run("absolute", func(t *testing.T) {
		u, absR, _ := mouseReleaseGadget(t, Devices{AbsoluteMouse: true})
		if err := u.AbsMouseReport(100, 200, 1); err != nil {
			t.Fatal(err)
		}
		expectReport(t, absR, []byte{1, 1, 100, 0, 200, 0})

		fillPipeBuffer(t, u.absMouseHidFile)
		if err := u.AbsMouseReport(100, 200, 0); err != nil {
			t.Fatal(err)
		}
		drainPipe(t, absR)

		if err := u.MoveMouse(1, 0); err != nil {
			t.Fatal(err)
		}
		expectReport(t, absR, []byte{1, 0, 100 + absMouseMoveStep, 0, 200, 0})
	})
	t.Run("relative", func(t *testing.T) {
		u, _, relR := mouseReleaseGadget(t, Devices{RelativeMouse: true})
		if err := u.RelMouseReport(0, 0, 2); err != nil {
			t.Fatal(err)
		}
		expectReport(t, relR, []byte{2, 0, 0, 0, 0})

		fillPipeBuffer(t, u.relMouseHidFile)
		if err := u.RelMouseReport(0, 0, 0); err != nil {
			t.Fatal(err)
		}
		drainPipe(t, relR)

		if err := u.MoveMouse(1, 0); err != nil {
			t.Fatal(err)
		}
		expectReport(t, relR, []byte{0, 1, 0, 0, 0})
	})
}
