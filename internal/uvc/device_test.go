package uvc

import (
	"bytes"
	"image"
	"image/jpeg"
	"testing"
)

func testJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewGray(image.Rect(0, 0, w, h)), nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestFrameSlotKeepsOnlyTheNewestFrame(t *testing.T) {
	stream := Stream{Width: 640, Height: 480, MaxSize: 640 * 480 / 2}
	first, second := testJPEG(t, 640, 480), append(testJPEG(t, 640, 480), 0)
	var s frameSlot
	s.push(first, stream, true)
	s.push(second, stream, true)
	buf := make([]byte, stream.MaxSize)
	n, fresh := s.copyTo(buf, false)
	if !fresh || !bytes.Equal(buf[:n], second) {
		t.Fatal("the host did not get the newest frame")
	}
	if n, _ := s.copyTo(buf, false); n != 0 {
		t.Fatal("the same frame went to the host twice without a keep-alive")
	}
	n, fresh = s.copyTo(buf, true)
	if fresh || !bytes.Equal(buf[:n], second) {
		t.Fatal("the keep-alive did not repeat the last frame")
	}
	if st := s.snapshot(); st.Received != 2 || st.Dropped != 1 {
		t.Fatalf("received %d dropped %d, want 2 and 1", st.Received, st.Dropped)
	}
}

func TestFrameSlotKeepsItsFrameWhenTheSenderReusesTheBuffer(t *testing.T) {
	stream := Stream{Width: 640, Height: 480, MaxSize: 640 * 480 / 2}
	frame := testJPEG(t, 640, 480)
	want := bytes.Clone(frame)
	var s frameSlot
	s.push(frame, stream, true)
	clear(frame)
	buf := make([]byte, stream.MaxSize)
	if n, _ := s.copyTo(buf, false); !bytes.Equal(buf[:n], want) {
		t.Fatal("the frame changed after the sender reused its buffer")
	}
}

func TestFrameSlotSkipsAFrameLargerThanTheHostBuffer(t *testing.T) {
	stream := Stream{Width: 640, Height: 480, MaxSize: 640 * 480 / 2}
	frame := testJPEG(t, 640, 480)
	var s frameSlot
	s.push(frame, stream, true)
	if n, _ := s.copyTo(make([]byte, len(frame)-1), false); n != 0 {
		t.Fatal("a frame larger than the buffer was queued")
	}
}

func TestFrameSlotRejectsFramesTheHostDidNotNegotiate(t *testing.T) {
	stream := Stream{Width: 640, Height: 480, MaxSize: 640 * 480 / 2}
	cases := []struct {
		name      string
		frame     []byte
		streaming bool
	}{
		{"other size", testJPEG(t, 1280, 720), true},
		{"not a JPEG", []byte("not a jpeg"), true},
		{"larger than the buffer", append(testJPEG(t, 640, 480), make([]byte, 640*480/2)...), true},
		{"host not streaming", testJPEG(t, 640, 480), false},
	}
	for _, tc := range cases {
		var s frameSlot
		if s.push(tc.frame, stream, tc.streaming) {
			t.Errorf("%s: accepted", tc.name)
		}
		if n, _ := s.copyTo(make([]byte, len(tc.frame)), true); n != 0 {
			t.Errorf("%s: the frame reached the host", tc.name)
		}
	}
}

func TestFrameSlotResetForgetsTheLastFrame(t *testing.T) {
	stream := Stream{Width: 640, Height: 480, MaxSize: 640 * 480 / 2}
	var s frameSlot
	s.push(testJPEG(t, 640, 480), stream, true)
	placeholder := testJPEG(t, 640, 480)
	placeholder = append(placeholder, 0)
	s.reset(placeholder)
	buf := make([]byte, stream.MaxSize)
	if n, fresh := s.copyTo(buf, false); !fresh || !bytes.Equal(buf[:n], placeholder) {
		t.Fatal("a new stream did not start with the placeholder")
	}
	s.reset(nil)
	if n, _ := s.copyTo(buf, true); n != 0 {
		t.Fatal("a frame from before the reset is still there")
	}
}
