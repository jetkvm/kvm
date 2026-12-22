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
	go proxy.handleVideoFrame(app, proxy.retainVideoRing())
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

func TestSHMDescriptorStaysInTheRingOfItsConnection(t *testing.T) {
	oldRing, err := newSHMRing()
	if err != nil {
		t.Fatalf("newSHMRing: %v", err)
	}
	defer oldRing.release()
	newRing, err := newSHMRing()
	if err != nil {
		t.Fatalf("newSHMRing: %v", err)
	}
	defer newRing.release()

	got := make(chan []byte, 1)
	logger := zerolog.Nop()
	proxy := &NativeProxy{
		logger: &logger,
		options: &nativeProxyOptions{
			OnJPEGFrameBuffer: func(fb *FrameBuffer, _ time.Duration) {
				got <- bytes.Clone(fb.FrameBytes())
			},
		},
	}
	oldRing.retain()
	proxy.setVideoRing(oldRing)
	accepted := proxy.retainVideoRing()

	// The native process restarts before the handler of the old connection runs.
	newRing.retain()
	proxy.setVideoRing(newRing)
	t.Cleanup(func() { proxy.setVideoRing(nil) })

	const slot = 0
	oldPayload, newPayload := []byte("frame of the old process"), []byte("frame of the new process")
	oldOffset, _, _ := oldRing.slotBounds(slot)
	copy(oldRing.mem[oldOffset+ringHeadroom:], oldPayload)
	atomic.StoreUint32(oldRing.slotRefPtr(slot), 1)
	newOffset, _, _ := newRing.slotBounds(slot)
	copy(newRing.mem[newOffset+ringHeadroom:], newPayload)
	atomic.StoreUint32(newRing.slotRefPtr(slot), 1)

	app, process := net.Pipe()
	done := make(chan struct{})
	go func() {
		proxy.handleVideoFrame(app, accepted)
		close(done)
	}()

	var msg [videoFrameHeaderSize + videoFrameSHMTrailer]byte
	binary.LittleEndian.PutUint32(msg[0:4], uint32(len(oldPayload)))
	msg[12] = videoFrameKindJPEG | videoFrameKindSHMMask
	binary.LittleEndian.PutUint32(msg[13:17], slot)
	if _, err := process.Write(msg[:]); err != nil {
		t.Fatalf("write shm descriptor: %v", err)
	}
	select {
	case frame := <-got:
		if !bytes.Equal(frame, oldPayload) {
			t.Fatalf("frame = %q, want the frame of the old process", frame)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for the frame")
	}
	_ = process.Close()
	<-done
	if refs := atomic.LoadUint32(newRing.slotRefPtr(slot)); refs != 1 {
		t.Fatalf("the slot of the new process has %d references, want 1", refs)
	}
	if refs := atomic.LoadUint32(oldRing.slotRefPtr(slot)); refs != 0 {
		t.Fatalf("the slot of the old process has %d references, want 0", refs)
	}
}
