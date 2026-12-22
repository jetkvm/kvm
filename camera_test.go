package kvm

import (
	"bytes"
	"encoding/binary"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/jetkvm/kvm/internal/usbgadget"
	"github.com/jetkvm/kvm/internal/uvc"
)

func chunk(last bool, payload []byte) []byte {
	flag := byte(0)
	if last {
		flag = cameraChunkEnd
	}
	return append([]byte{flag}, payload...)
}

func TestCameraAssemblerJoinsChunks(t *testing.T) {
	var a cameraAssembler
	if f, ended := a.add(chunk(false, []byte("abc")), 100, time.Time{}); f != nil || ended {
		t.Fatalf("frame %q (ended %v) before the last chunk", f, ended)
	}
	if f, _ := a.add(chunk(true, []byte("def")), 100, time.Time{}); string(f) != "abcdef" {
		t.Fatalf("frame %q, want abcdef", f)
	}
	if f, _ := a.add(chunk(true, []byte("xy")), 100, time.Time{}); string(f) != "xy" {
		t.Fatalf("next frame %q, want xy", f)
	}
}

func TestCameraAssemblerDropsOversizedFrame(t *testing.T) {
	var a cameraAssembler
	a.add(chunk(false, bytes.Repeat([]byte{1}, 8)), 10, time.Time{})
	a.add(chunk(false, bytes.Repeat([]byte{2}, 8)), 10, time.Time{})
	if f, _ := a.add(chunk(true, []byte{3}), 10, time.Time{}); f != nil {
		t.Fatalf("oversized frame of %d bytes passed", len(f))
	}
	if len(a.frame) != 0 {
		t.Fatalf("assembler kept %d bytes after the dropped frame", len(a.frame))
	}
	if f, _ := a.add(chunk(true, []byte("ok")), 10, time.Time{}); string(f) != "ok" {
		t.Fatalf("frame after a dropped frame %q, want ok", f)
	}
}

func TestCameraAssemblerDropsEverythingWithoutHostStream(t *testing.T) {
	var a cameraAssembler
	if f, _ := a.add(chunk(true, []byte{0xff, 0xd8}), 0, time.Time{}); f != nil {
		t.Fatal("frame passed while the host does not stream")
	}
}

func TestCameraAssemblerAcknowledgesEveryFrameTheBrowserSent(t *testing.T) {
	var a cameraAssembler
	steps := []struct {
		name    string
		chunks  [][]byte
		maxSize int
	}{
		{"a frame the host takes", [][]byte{chunk(false, []byte("ab")), chunk(true, []byte("cd"))}, 100},
		{"an oversized frame", [][]byte{chunk(false, bytes.Repeat([]byte{1}, 20)), chunk(true, []byte{2})}, 10},
		{"a frame while the host does not stream", [][]byte{chunk(true, []byte{0xff, 0xd8})}, 0},
	}
	for i, step := range steps {
		for j, c := range step.chunks {
			_, ended := a.add(c, step.maxSize, time.Time{})
			if last := j == len(step.chunks)-1; ended != last {
				t.Fatalf("%s: chunk %d ended=%v, want %v", step.name, j, ended, last)
			}
		}
		if got, want := binary.LittleEndian.Uint32(a.ack()), uint32(i+1); got != want {
			t.Fatalf("%s: acknowledged frame %d, want %d", step.name, got, want)
		}
	}
}

func TestCameraAssemblerReportsHowLongTheFrameTookToArrive(t *testing.T) {
	var a cameraAssembler
	start := time.Unix(100, 0)
	a.add(chunk(false, []byte("a")), 100, start)
	a.add(chunk(false, []byte("b")), 100, start.Add(20*time.Millisecond))
	a.add(chunk(true, []byte("c")), 100, start.Add(45*time.Millisecond))
	if got := binary.LittleEndian.Uint16(a.ack()[4:]); got != 45 {
		t.Fatalf("first frame took %d ms, want 45", got)
	}
	a.add(chunk(true, []byte("d")), 100, start.Add(300*time.Millisecond))
	if got := binary.LittleEndian.Uint16(a.ack()[4:]); got != 0 {
		t.Fatalf("one-chunk frame took %d ms, want 0", got)
	}
}

func TestCameraFrameBudgetFollowsBusRate(t *testing.T) {
	cases := []struct {
		stream uvc.Stream
		want   int
	}{
		{uvc.Stream{Width: 1280, Height: 720, Interval: time.Second / 30, MaxSize: 460800}, 272533},
		{uvc.Stream{Width: 1280, Height: 720, Interval: time.Second / 15, MaxSize: 460800}, 460800},
		{uvc.Stream{Width: 640, Height: 480, Interval: time.Second / 30, MaxSize: 153600}, 153600},
	}
	for _, c := range cases {
		if got := cameraFrameBudget(c.stream); got != c.want {
			t.Errorf("%dx%d every %v: budget %d, want %d", c.stream.Width, c.stream.Height, c.stream.Interval, got, c.want)
		}
	}
}

func useUsbDevices(t *testing.T, current usbgadget.Devices) {
	t.Helper()
	previousConfig, previousGadget := config, gadget
	t.Cleanup(func() { config, gadget = previousConfig, previousGadget })
	config = &Config{UsbDevices: &current}
	gadget = usbgadget.NewUsbGadget("test", &current, nil, nil)
}

func TestSetUsbDevicesRefusesASetThatDoesNotFit(t *testing.T) {
	current := usbgadget.Devices{AbsoluteMouse: true, RelativeMouse: true, Keyboard: true, MassStorage: true}
	useUsbDevices(t, current)

	refused := current
	refused.Camera = true
	if err := rpcSetUsbDevices(usbDeviceSet{Devices: refused}); !errors.Is(err, usbgadget.ErrEndpointLayout) {
		t.Fatalf("got %v, want ErrEndpointLayout", err)
	}
	if *config.UsbDevices != current {
		t.Fatalf("stored devices %+v, want %+v", *config.UsbDevices, current)
	}
}

func TestSetUsbPointerTypeRefusesWhenTheAbsoluteMouseDoesNotFit(t *testing.T) {
	current := usbgadget.Devices{RelativeMouse: true, Keyboard: true, MassStorage: true, Camera: true}
	useUsbDevices(t, current)
	config.UsbPointerType = usbgadget.PointerMouse
	if err := gadget.CheckDeviceSet(current, false); err != nil {
		t.Fatalf("the starting set does not fit: %v", err)
	}

	if err := rpcSetUsbPointerType("touch"); !errors.Is(err, usbgadget.ErrEndpointLayout) {
		t.Fatalf("got %v, want ErrEndpointLayout", err)
	}
	if err := rpcSetUsbPointerType("finger"); err == nil {
		t.Error("an unknown type was accepted")
	}
	if config.UsbPointerType != usbgadget.PointerMouse || *config.UsbDevices != current {
		t.Errorf("a refused type changed the config: %q %+v", config.UsbPointerType, *config.UsbDevices)
	}
}

func TestSetUsbPointerTypeKeepsTheOldTypeWhenTheSaveFails(t *testing.T) {
	current := usbgadget.Devices{RelativeMouse: true, Keyboard: true}
	useUsbDevices(t, current)
	config.UsbPointerType = usbgadget.PointerPen
	previousPath := configPath
	t.Cleanup(func() { configPath = previousPath })
	configPath = filepath.Join(t.TempDir(), "missing", "kvm_config.json")

	if err := rpcSetUsbPointerType("touch"); err == nil {
		t.Fatal("a failed save was reported as a success")
	}
	if config.UsbPointerType != usbgadget.PointerPen || *config.UsbDevices != current {
		t.Errorf("after a failed save: %q %+v", config.UsbPointerType, *config.UsbDevices)
	}
}

func TestSetUsbPointerTypeKeepsTheOldTypeWhenTheGadgetFails(t *testing.T) {
	current := usbgadget.Devices{RelativeMouse: true, Keyboard: true}
	useUsbDevices(t, current)
	config.UsbPointerType = usbgadget.PointerPen
	previousPath := configPath
	t.Cleanup(func() { configPath = previousPath })
	configPath = filepath.Join(t.TempDir(), "kvm_config.json")

	if err := rpcSetUsbPointerType("touch"); err == nil {
		t.Fatal("a failed gadget change was reported as a success")
	}
	if config.UsbPointerType != usbgadget.PointerPen || *config.UsbDevices != current {
		t.Errorf("after a failed gadget change: %q %+v", config.UsbPointerType, *config.UsbDevices)
	}
}
