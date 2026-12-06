package uvc

import (
	"errors"
	"sync"
)

var (
	ErrUnsupported = errors.New("uvc: unsupported platform")
	ErrNodeRemoved = errors.New("uvc: video node removed")
)

type Config struct {
	Path          string
	Frames        []Frame
	MaxPayload    uint32
	ControlIntf   uint8
	StreamingIntf uint8
	Buffers       int
	Placeholder   func(width, height int) []byte
	OnStream      func(stream Stream, streaming bool)
}

type Stats struct {
	Received  uint64
	Queued    uint64
	Repeated  uint64
	Dropped   uint64
	Mismatch  uint64
	Streaming bool
	Stream    Stream
}

type frameSlot struct {
	mu     sync.Mutex
	latest []byte
	fresh  bool
	stats  Stats
}

func (s *frameSlot) push(jpeg []byte, stream Stream, streaming bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stats.Received++
	if !streaming {
		s.stats.Dropped++
		return false
	}
	w, h, ok := JPEGSize(jpeg)
	if !ok || w != stream.Width || h != stream.Height || len(jpeg) > stream.MaxSize {
		s.stats.Mismatch++
		return false
	}
	if s.fresh {
		s.stats.Dropped++
	}
	s.set(jpeg)
	return true
}

func (s *frameSlot) set(frame []byte) {
	s.latest = append(s.latest[:0], frame...)
	s.fresh = true
}

func (s *frameSlot) copyTo(dst []byte, repeat bool) (n int, fresh bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.fresh && !repeat {
		return 0, false
	}
	fresh, s.fresh = s.fresh, false
	if len(s.latest) > len(dst) {
		return 0, false
	}
	return copy(dst, s.latest), fresh
}

func (s *frameSlot) reset(first []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.latest, s.fresh = s.latest[:0], false
	if len(first) > 0 {
		s.set(first)
	}
}

func (s *frameSlot) snapshot() Stats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stats
}
