// Package framehub fans encoded video frames out from the native video
// pipeline to in-process subscribers (screenshot, recording, ...), so they
// don't need a WebRTC loopback to the device itself.
package framehub

import (
	"sync"
	"sync/atomic"
	"time"
)

// Frame is one encoded video frame as produced by the native pipeline
// (Annex-B H.264 or H.265). Data is owned by the receiver.
type Frame struct {
	Data     []byte
	Duration time.Duration
}

// Hub distributes frames to subscribers. The zero value is ready to use.
type Hub struct {
	mu   sync.RWMutex
	subs map[*Subscription]struct{}
}

// Subscription receives frames on C until Close is called.
type Subscription struct {
	C       <-chan Frame
	ch      chan Frame
	hub     *Hub
	dropped atomic.Uint64
	closed  bool // guarded by hub.mu
}

// Subscribe registers a subscriber with a buffer of the given size (min 1).
// A subscriber that falls behind loses frames rather than stalling the
// pipeline; see Subscription.Dropped.
func (h *Hub) Subscribe(buffer int) *Subscription {
	if buffer < 1 {
		buffer = 1
	}
	ch := make(chan Frame, buffer)
	s := &Subscription{C: ch, ch: ch, hub: h}

	h.mu.Lock()
	if h.subs == nil {
		h.subs = make(map[*Subscription]struct{})
	}
	h.subs[s] = struct{}{}
	h.mu.Unlock()
	return s
}

// Publish delivers a frame to every subscriber without blocking. The frame
// is copied once, only when there is at least one subscriber, because the
// native layer may reuse its buffer after the callback returns. Subscribers
// share that copy and must treat it as read-only.
func (h *Hub) Publish(data []byte, duration time.Duration) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if len(h.subs) == 0 {
		return
	}
	f := Frame{Data: append([]byte(nil), data...), Duration: duration}
	for s := range h.subs {
		select {
		case s.ch <- f:
		default:
			s.dropped.Add(1)
		}
	}
}

// Count returns the number of active subscribers.
func (h *Hub) Count() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.subs)
}

// Dropped returns how many frames this subscriber missed by being too slow.
func (s *Subscription) Dropped() uint64 { return s.dropped.Load() }

// Close unregisters the subscriber and closes C. It is safe to call more
// than once.
func (s *Subscription) Close() {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	delete(s.hub.subs, s)
	close(s.ch)
}
