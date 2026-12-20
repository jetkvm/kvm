package vnc

import (
	"bytes"
	"image"
	"image/color"
	"sync/atomic"
	"testing"
)

type testFrameBuffer struct {
	backing []byte
	data    []byte
	width   int
	height  int
	refs    atomic.Int32
}

func newTestFrameBuffer(payload []byte, width, height, headroom int) *testFrameBuffer {
	backing := make([]byte, headroom+len(payload))
	copy(backing[headroom:], payload)
	fb := &testFrameBuffer{
		backing: backing,
		data:    backing[headroom:],
		width:   width,
		height:  height,
	}
	fb.refs.Store(1)
	return fb
}

func (f *testFrameBuffer) FrameBytes() []byte           { return f.data }
func (f *testFrameBuffer) FrameSize() (int, int)        { return f.width, f.height }
func (f *testFrameBuffer) HeadroomCap() int             { return len(f.backing) - len(f.data) }
func (f *testFrameBuffer) FrameWithPrefix(n int) []byte { return f.backing[f.HeadroomCap()-n:] }
func (f *testFrameBuffer) Retain()                      { f.refs.Add(1) }
func (f *testFrameBuffer) Release()                     { f.refs.Add(-1) }

func TestPushJPEGFrameZeroCopyAndRefcounts(t *testing.T) {
	b := startBench(t, &fakeAuth{vncPassword: testVNCKey})
	v := b.connect(t, encodingTight, encodingQualityLow+6)
	v.request(false)

	payload1 := picture(testWidth, testHeight, red, image.Rectangle{}, red)
	fb1 := newTestFrameBuffer(payload1, testWidth, testHeight, 32)
	b.server.PushJPEGFrame(fb1)
	fb1.Release()

	rects := v.update()
	if len(rects) != 1 || rects[0].Encoding != encodingTight {
		t.Fatalf("got rectangles %+v, want 1 Tight JPEG rectangle", rects)
	}
	if !bytes.Equal(rects[0].data, payload1) {
		t.Fatalf("received JPEG payload mismatch")
	}

	payload2 := picture(testWidth, testHeight, green, image.Rectangle{}, green)
	fb2 := newTestFrameBuffer(payload2, testWidth, testHeight, 32)
	v.request(true)
	b.server.PushJPEGFrame(fb2)
	fb2.Release()

	rects = v.update()
	if len(rects) != 1 || !bytes.Equal(rects[0].data, payload2) {
		t.Fatalf("second JPEG payload mismatch")
	}
	eventually(t, "replaced JPEG frame refcount drops to 0", func() bool {
		return fb1.refs.Load() == 0
	})

	b.server.Close()
	if refs := fb2.refs.Load(); refs != 0 {
		t.Fatalf("after Close, fb2 refs = %d, want 0", refs)
	}
}

func TestPushJPEGFrameSkipsARepeatedPicture(t *testing.T) {
	b := startBench(t, &fakeAuth{vncPassword: testVNCKey})
	v := b.connect(t, encodingTight, encodingQualityLow+6)
	v.request(false)

	payload := picture(testWidth, testHeight, red, image.Rectangle{}, red)
	first := newTestFrameBuffer(payload, testWidth, testHeight, 32)
	b.server.PushJPEGFrame(first)
	first.Release()
	if rects := v.update(); len(rects) != 1 || !bytes.Equal(rects[0].data, payload) {
		t.Fatalf("first update %+v, want the picture", rects)
	}

	repeat := newTestFrameBuffer(payload, testWidth, testHeight, 32)
	b.server.PushJPEGFrame(repeat)
	repeat.Release()
	if refs := repeat.refs.Load(); refs != 0 {
		t.Fatalf("the server kept %d references to a repeated picture, want 0", refs)
	}
	// The writer drops its own reference after it has sent the bytes.
	eventually(t, "only the server holds the picture on show", func() bool { return first.refs.Load() == 1 })
}

func TestPushJPEGFrameAfterCloseHoldsNoFrame(t *testing.T) {
	b := startBench(t, &fakeAuth{vncPassword: testVNCKey})
	b.server.Close()

	frame := newTestFrameBuffer(picture(testWidth, testHeight, red, image.Rectangle{}, red), testWidth, testHeight, 32)
	b.server.PushJPEGFrame(frame)
	frame.Release()
	if refs := frame.refs.Load(); refs != 0 {
		t.Fatalf("a closed server holds %d references to a new picture, want 0", refs)
	}
}

func TestPushH264FrameZeroCopyAndRefcounts(t *testing.T) {
	b := startBench(t, &fakeAuth{vncPassword: testVNCKey})
	b.server.SetScreen(Screen{Width: testWidth, Height: testHeight, Signal: true, H264: true})
	v := b.connect(t, encodingH264)
	eventually(t, "viewer is in H.264 mode", func() bool {
		clients := b.server.Clients()
		return len(clients) == 1 && clients[0].Mode == ModeH264
	})
	v.request(false)

	fbKey := newTestFrameBuffer(keyframeH264, testWidth, testHeight, 32)
	b.server.PushH264Frame(fbKey)
	fbKey.Release()

	rects := v.update()
	if len(rects) != 1 || rects[0].Encoding != encodingH264 || !bytes.Equal(rects[0].data, keyframeH264) {
		t.Fatalf("keyframe mismatch: %+v", rects)
	}

	v.request(true)
	fbDelta := newTestFrameBuffer(deltaH264, testWidth, testHeight, 32)
	b.server.PushH264Frame(fbDelta)
	fbDelta.Release()

	rects = v.update()
	if len(rects) != 1 || rects[0].Encoding != encodingH264 || !bytes.Equal(rects[0].data, deltaH264) {
		t.Fatalf("delta mismatch: %+v", rects)
	}

	eventually(t, "H.264 frame refcounts drop to 0", func() bool {
		return fbKey.refs.Load() == 0 && fbDelta.refs.Load() == 0
	})
}

func TestWriteRawMatchesColorYCbCrToRGB(t *testing.T) {
	img := image.NewYCbCr(image.Rect(0, 0, 17, 11), image.YCbCrSubsampleRatio420)
	for i := range img.Y {
		img.Y[i] = uint8((i*37 + 13) & 0xff)
	}
	for i := range img.Cb {
		img.Cb[i] = uint8((i*53 + 7) & 0xff)
		img.Cr[i] = uint8((i*97 + 19) & 0xff)
	}

	formats := []pixelFormat{
		serverPixelFormat, // 32bpp LE RGB888
		{BitsPerPixel: 32, Depth: 24, BigEndian: 1, TrueColor: 1, RedMax: 255, GreenMax: 255, BlueMax: 255, RedShift: 16, GreenShift: 8, BlueShift: 0},
		{BitsPerPixel: 16, Depth: 16, BigEndian: 0, TrueColor: 1, RedMax: 31, GreenMax: 63, BlueMax: 31, RedShift: 11, GreenShift: 5, BlueShift: 0},
		{BitsPerPixel: 8, Depth: 8, BigEndian: 0, TrueColor: 1, RedMax: 7, GreenMax: 7, BlueMax: 3, RedShift: 5, GreenShift: 2, BlueShift: 0},
	}
	areas := []image.Rectangle{
		image.Rect(0, 0, 17, 11),
		image.Rect(1, 1, 16, 10), // odd X start and odd width
	}

	for _, format := range formats {
		for _, area := range areas {
			var got bytes.Buffer
			if _, err := writeRaw(&got, img, area, format, nil); err != nil {
				t.Fatalf("writeRaw failed: %v", err)
			}

			var want bytes.Buffer
			writeRectangle(&want, area.Min.X, area.Min.Y, area.Dx(), area.Dy(), encodingRaw)
			bpp := int(format.BitsPerPixel / 8)
			pixel := make([]byte, bpp)
			for y := area.Min.Y; y < area.Max.Y; y++ {
				for x := area.Min.X; x < area.Max.X; x++ {
					r, g, b := color.YCbCrToRGB(img.Y[img.YOffset(x, y)], img.Cb[img.COffset(x, y)], img.Cr[img.COffset(x, y)])
					format.put(pixel, r, g, b)
					want.Write(pixel)
				}
			}
			if !bytes.Equal(got.Bytes(), want.Bytes()) {
				t.Fatalf("writeRaw mismatch for format=%+v area=%v", format, area)
			}
		}
	}
}
