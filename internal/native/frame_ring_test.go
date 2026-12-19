//go:build linux

package native

import (
	"bytes"
	"encoding/binary"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

func TestSHMRingDescriptorRoundTrip(t *testing.T) {
	ring, err := newSHMRing()
	if err != nil {
		t.Fatalf("newSHMRing: %v", err)
	}
	defer ring.release()

	gotCh := make(chan *FrameBuffer, 2)
	logger := zerolog.Nop()
	proxy := &NativeProxy{
		logger: &logger,
		options: &nativeProxyOptions{
			OnJPEGFrameBuffer: func(fb *FrameBuffer, _ time.Duration) {
				fb.Retain()
				gotCh <- fb
			},
		},
	}
	proxy.setVideoRing(ring)
	ring.retain() // keep alive for our test assertions after proxy drops its ref

	app, process := net.Pipe()
	go proxy.handleVideoFrame(app)
	t.Cleanup(func() {
		_ = process.Close()
		proxy.setVideoRing(nil)
	})

	payload := []byte("fake-jpeg-payload-bytes")
	slot := uint32(ringSmallCount) // first large slot
	offset, _, ok := ring.slotBounds(slot)
	if !ok {
		t.Fatalf("invalid slot %d", slot)
	}
	copy(ring.mem[offset+ringHeadroom:], payload)
	atomic.StoreUint32(ring.slotRefPtr(slot), 1)

	var msg [videoFrameHeaderSize + videoFrameSHMTrailer]byte
	binary.LittleEndian.PutUint32(msg[0:4], uint32(len(payload)))
	binary.LittleEndian.PutUint64(msg[4:12], 12345)
	msg[12] = videoFrameKindJPEG | videoFrameKindSHMMask
	binary.LittleEndian.PutUint32(msg[13:17], slot)
	binary.LittleEndian.PutUint16(msg[17:19], 1920)
	binary.LittleEndian.PutUint16(msg[19:21], 1080)

	if _, err := process.Write(msg[:]); err != nil {
		t.Fatalf("write shm descriptor: %v", err)
	}

	select {
	case fb := <-gotCh:
		if !bytes.Equal(fb.FrameBytes(), payload) {
			t.Fatalf("payload = %q, want %q", fb.FrameBytes(), payload)
		}
		if w, h := fb.FrameSize(); w != 1920 || h != 1080 {
			t.Fatalf("size = %dx%d, want 1920x1080", w, h)
		}
		if fb.HeadroomCap() != ringHeadroom {
			t.Fatalf("headroom = %d, want %d", fb.HeadroomCap(), ringHeadroom)
		}
		framed := fb.FrameWithPrefix(4)
		copy(framed[:4], []byte{1, 2, 3, 4})
		if !bytes.Equal(framed[4:], payload) {
			t.Fatalf("prefix corrupted payload")
		}
		fb.Release()
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for SHM frame")
	}

	// Wait briefly for handleVideoFrame's own fb.Release() to complete.
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if atomic.LoadUint32(ring.slotRefPtr(slot)) == 0 {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("slot refcount = %d, want 0", atomic.LoadUint32(ring.slotRefPtr(slot)))
}
