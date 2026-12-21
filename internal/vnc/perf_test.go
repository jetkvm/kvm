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

// wantStreamRate waits for the viewers to ask for a picture, then checks the
// rate that the server sets for them. The server sets the rate after a viewer
// starts, so the check first has the server go through its viewers again:
// without that, the rate of an earlier, smaller group could pass.
func wantStreamRate(t *testing.T, b *bench, what string, viewers, fps int) {
	t.Helper()
	eventually(t, what+": viewers that watch", func() bool { return b.watching() == viewers })
	b.server.apply(false)
	_, _, calls, _ := b.video.state()
	if len(calls) == 0 {
		t.Fatalf("%s: the server did not set the JPEG stream", what)
	}
	if last := calls[len(calls)-1]; !last.enabled || last.fps != fps {
		t.Fatalf("%s: the JPEG stream is %+v, want it on at %d fps", what, last, fps)
	}
}

// watching counts the viewers that have asked for a picture.
func (b *bench) watching() int {
	b.server.mu.Lock()
	defer b.server.mu.Unlock()
	started := 0
	for c := range b.server.clients {
		if c.started {
			started++
		}
	}
	return started
}

// watch connects a viewer that has asked for its first picture.
func (b *bench) watch(t *testing.T, encodings ...int32) *viewer {
	t.Helper()
	v := b.connect(t, encodings...)
	v.request(false)
	return v
}

func TestJPEGStreamRateDropsAsViewersJoin(t *testing.T) {
	b := startBench(t, &fakeAuth{vncPassword: testVNCKey})
	b.watch(t, encodingTight, encodingQualityLow+6)
	wantStreamRate(t, b, "one JPEG viewer gets 60 fps", 1, 60)
	b.watch(t, encodingTight, encodingQualityLow+6)
	wantStreamRate(t, b, "two JPEG viewers get 60 fps", 2, 60)
	third := b.watch(t, encodingTight, encodingQualityLow+6)
	wantStreamRate(t, b, "three JPEG viewers get 24 fps", 3, 24)
	b.watch(t, encodingTight, encodingQualityLow+6)
	wantStreamRate(t, b, "four JPEG viewers get 18 fps", 4, 18)

	_ = third.conn.Close()
	wantStreamRate(t, b, "the rate goes back to 24 fps when a viewer leaves", 3, 24)
}

func TestJPEGStreamRateForARawViewer(t *testing.T) {
	b := startBench(t, &fakeAuth{vncPassword: testVNCKey})
	b.watch(t, encodingRaw)
	wantStreamRate(t, b, "a raw viewer alone gets 4 fps", 1, 4)
	b.watch(t, encodingTight, encodingQualityLow+6)
	wantStreamRate(t, b, "a JPEG viewer raises the rate to 60 fps", 2, 60)
}

func TestJPEGStreamRateWithAWebSession(t *testing.T) {
	b := startBench(t, &fakeAuth{vncPassword: testVNCKey})
	b.watch(t, encodingTight, encodingQualityLow+6)
	wantStreamRate(t, b, "one JPEG viewer gets 60 fps", 1, 60)

	b.server.SetCoexistence(true)
	wantStreamRate(t, b, "a web session holds the rate at 25 fps", 1, 25)
	b.server.SetCoexistence(false)
	wantStreamRate(t, b, "the rate goes back to 60 fps when the web session ends", 1, 60)
}

func TestAClosedServerLeavesTheJPEGStreamAlone(t *testing.T) {
	b := startBench(t, &fakeAuth{vncPassword: testVNCKey})
	b.watch(t, encodingTight, encodingQualityLow+6)
	wantStreamRate(t, b, "one JPEG viewer gets 60 fps", 1, 60)

	// The request to stop the stream fails, so the server closes without
	// knowledge of the state of the stream.
	b.video.mu.Lock()
	b.video.streamFails = 1
	b.video.mu.Unlock()
	b.server.Close()
	_, _, atClose, _ := b.video.state()
	if last := atClose[len(atClose)-1]; last.enabled {
		t.Fatalf("the last request before the close was %+v, want a request to stop the stream", last)
	}

	// The video now belongs to the next server.
	b.server.SetCoexistence(true)
	b.server.Refresh()
	if _, _, after, _ := b.video.state(); len(after) != len(atClose) {
		t.Fatalf("a closed server set the JPEG stream again: %+v", after[len(atClose):])
	}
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

func TestJPEGStreamRateForATLSViewer(t *testing.T) {
	b := startBench(t, &fakeAuth{password: testPassword})
	v := b.dial(t)
	v.securityTypes()
	v.vencrypt(vencryptX509Plain)
	v.send(uint32(0), uint32(len(testPassword)))
	v.write([]byte(testPassword))
	if result := v.u32(); result != 0 {
		t.Fatalf("security result %d", result)
	}
	v.init()
	v.setEncodings(encodingTight, encodingQualityLow+6)
	v.request(false)
	wantStreamRate(t, b, "a JPEG viewer on TLS gets 35 fps", 1, 35)
}
