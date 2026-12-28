package native

import (
	"encoding/binary"
	"os"
	"sync/atomic"
	"unsafe"
)

// Shared-memory ring layout mirrored in internal/native/cgo/video_ring.h.
const (
	ringMagic        uint32 = 0x4A4B5652 // "JKVR"
	ringVersion      uint32 = 1
	ringHeaderBytes         = 4096
	ringHeadroom            = 32
	ringRefcntOffset        = 64
	ringSmallCount          = 32
	ringSmallStride         = 64 * 1024
	ringLargeCount          = 8
	ringLargeStride         = 512 * 1024
	ringTotalSlots          = ringSmallCount + ringLargeCount
	ringTotalBytes          = ringHeaderBytes +
		ringSmallCount*ringSmallStride +
		ringLargeCount*ringLargeStride

	videoFrameSHMTrailer = 8 // slot(4) + width(2) + height(2)
)

// videoFrameKindSHMMask marks a frame whose bytes are in the shared-memory ring.
const videoFrameKindSHMMask byte = 0x80

// FrameBuffer is a reference-counted video or JPEG frame backed either by the
// shared-memory ring (zero-copy from the native C process) or an ordinary slice.
// Headroom bytes immediately before Data allow VNC to frame wire headers once
// in-place with zero copies.
type FrameBuffer struct {
	Data   []byte
	Width  int
	Height int

	backing []byte // [0:ringHeadroom] is headroom, [ringHeadroom:] is Data
	ring    *shmRing
	slot    uint32
}

// WrapFrameSlice creates a FrameBuffer backed by a regular Go byte slice.
func WrapFrameSlice(data []byte, width, height int) *FrameBuffer {
	return &FrameBuffer{
		Data:   data,
		Width:  width,
		Height: height,
	}
}

// HeadroomCap returns how many prefix bytes can be written directly before Data.
func (fb *FrameBuffer) HeadroomCap() int {
	if fb == nil || len(fb.backing) < ringHeadroom {
		return 0
	}
	return ringHeadroom
}

// FrameBytes returns the encoded frame payload.
func (fb *FrameBuffer) FrameBytes() []byte {
	if fb == nil {
		return nil
	}
	return fb.Data
}

// FrameSize returns the known frame dimensions, or (0, 0) if unknown.
func (fb *FrameBuffer) FrameSize() (int, int) {
	if fb == nil {
		return 0, 0
	}
	return fb.Width, fb.Height
}

// FrameWithPrefix returns a slice starting prefixLen bytes before Data and
// ending at the end of Data. Caller must ensure 0 <= prefixLen <= HeadroomCap().
func (fb *FrameBuffer) FrameWithPrefix(prefixLen int) []byte {
	return fb.backing[ringHeadroom-prefixLen:]
}

// Retain increments the reference count on this frame buffer.
func (fb *FrameBuffer) Retain() {
	if fb == nil {
		return
	}
	if fb.ring != nil {
		fb.ring.retainSlot(fb.slot)
		fb.ring.retain()
	}
}

// Release decrements the reference count on this frame buffer. When the last
// reference is released, the underlying shared-memory slot becomes reusable by
// the native C encoder threads immediately.
func (fb *FrameBuffer) Release() {
	if fb == nil {
		return
	}
	if fb.ring != nil {
		fb.ring.releaseSlot(fb.slot)
		fb.ring.release()
	}
}

type shmRing struct {
	file *os.File
	mem  []byte
	refs atomic.Int32
}

func (r *shmRing) initHeader() {
	binary.LittleEndian.PutUint32(r.mem[0:4], ringMagic)
	binary.LittleEndian.PutUint32(r.mem[4:8], ringVersion)
	binary.LittleEndian.PutUint32(r.mem[8:12], ringSmallCount)
	binary.LittleEndian.PutUint32(r.mem[12:16], ringSmallStride)
	binary.LittleEndian.PutUint32(r.mem[16:20], ringLargeCount)
	binary.LittleEndian.PutUint32(r.mem[20:24], ringLargeStride)
	binary.LittleEndian.PutUint32(r.mem[24:28], ringHeadroom)
	clear(r.mem[ringRefcntOffset : ringRefcntOffset+ringTotalSlots*4])
}

func (r *shmRing) retain() {
	if r != nil {
		r.refs.Add(1)
	}
}

func (r *shmRing) release() {
	if r == nil {
		return
	}
	if r.refs.Add(-1) == 0 {
		r.destroy()
	}
}

func (r *shmRing) slotRefPtr(slot uint32) *uint32 {
	return (*uint32)(unsafe.Pointer(&r.mem[ringRefcntOffset+slot*4]))
}

func (r *shmRing) retainSlot(slot uint32) {
	atomic.AddUint32(r.slotRefPtr(slot), 1)
}

func (r *shmRing) releaseSlot(slot uint32) {
	atomic.AddUint32(r.slotRefPtr(slot), ^uint32(0))
}

func (r *shmRing) slotBounds(slot uint32) (offset, stride int, ok bool) {
	if slot < ringSmallCount {
		return ringHeaderBytes + int(slot)*ringSmallStride, ringSmallStride, true
	}
	if slot < ringTotalSlots {
		idx := int(slot - ringSmallCount)
		return ringHeaderBytes + ringSmallCount*ringSmallStride + idx*ringLargeStride, ringLargeStride, true
	}
	return 0, 0, false
}

// wrapSlot wraps a slot whose shared-memory refcount was already set to 1 by C.
func (r *shmRing) wrapSlot(slot uint32, length uint32, width, height int) (*FrameBuffer, bool) {
	if r == nil {
		return nil, false
	}
	offset, stride, ok := r.slotBounds(slot)
	if !ok || int(length) > stride-ringHeadroom {
		if ok {
			r.releaseSlot(slot)
		}
		return nil, false
	}
	r.retain()
	backing := r.mem[offset : offset+ringHeadroom+int(length)]
	return &FrameBuffer{
		Data:    backing[ringHeadroom:],
		Width:   width,
		Height:  height,
		backing: backing,
		ring:    r,
		slot:    slot,
	}, true
}
