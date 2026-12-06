package uvc

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"testing"
)

func encodeTestJPEG(t *testing.T, w, h int, progressive bool) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewGray(image.Rect(0, 0, w, h)), nil); err != nil {
		t.Fatal(err)
	}
	b := buf.Bytes()
	if progressive {
		i := bytes.Index(b, []byte{0xFF, 0xC0})
		b[i+1] = 0xC2
	}
	return b
}

func withSegment(b []byte, marker byte, payload []byte) []byte {
	seg := []byte{0xFF, marker, byte((len(payload) + 2) >> 8), byte(len(payload) + 2)}
	out := append([]byte{}, b[:2]...)
	out = append(out, seg...)
	out = append(out, payload...)
	return append(out, b[2:]...)
}

func TestJPEGSize(t *testing.T) {
	baseline := encodeTestJPEG(t, 1280, 720, false)
	fakeSOF := []byte{0xFF, 0xC0, 0x00, 0x11, 0x08, 0x00, 0x10, 0x00, 0x10}
	cases := []struct {
		name  string
		data  []byte
		w, h  int
		valid bool
	}{
		{"baseline", baseline, 1280, 720, true},
		{"progressive", encodeTestJPEG(t, 640, 480, true), 640, 480, true},
		{"APP1 segment holding SOF bytes", withSegment(baseline, 0xE1, fakeSOF), 1280, 720, true},
		{"fill bytes before a marker", append([]byte{0xFF, 0xD8, 0xFF}, baseline[2:]...), 1280, 720, true},
		{"truncated inside the headers", baseline[:20], 0, 0, false},
		{"PNG signature", []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x0dIHDR"), 0, 0, false},
		{"empty", nil, 0, 0, false},
		{"segment length past the end", []byte{0xFF, 0xD8, 0xFF, 0xE0, 0xFF, 0xFF}, 0, 0, false},
	}
	for _, tc := range cases {
		w, h, ok := JPEGSize(tc.data)
		if ok != tc.valid || w != tc.w || h != tc.h {
			t.Errorf("%s: %dx%d ok %v, want %dx%d ok %v", tc.name, w, h, ok, tc.w, tc.h, tc.valid)
		}
	}
}

func TestSolidJPEGDecodesToTheColor(t *testing.T) {
	c := color.YCbCr{Y: 90, Cb: 200, Cr: 60}
	b := SolidJPEG(1280, 720, c)
	img, err := jpeg.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	if got := img.Bounds().Size(); got != image.Pt(1280, 720) {
		t.Fatalf("size %v", got)
	}
	got, ok := img.At(640, 360).(color.YCbCr)
	if !ok {
		t.Fatalf("decoded color model %T", img.At(0, 0))
	}
	near := func(a, b uint8) bool { return a+2 >= b && b+2 >= a }
	if !near(got.Y, c.Y) || !near(got.Cb, c.Cb) || !near(got.Cr, c.Cr) {
		t.Fatalf("decoded %+v, want about %+v", got, c)
	}
	if len(b) > 1280*720/2 {
		t.Fatalf("%d bytes is more than the frame size limit", len(b))
	}
}

func BenchmarkJPEGSize(b *testing.B) {
	var buf bytes.Buffer
	_ = jpeg.Encode(&buf, image.NewGray(image.Rect(0, 0, 1920, 1080)), nil)
	data := buf.Bytes()
	b.SetBytes(int64(len(data)))
	for b.Loop() {
		JPEGSize(data)
	}
}
