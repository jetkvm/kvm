package ffs

import (
	"testing"
	"time"

	"github.com/jetkvm/kvm/internal/osservices"
	"github.com/rs/zerolog"
)

func TestTryWriteDoesNotWaitForRoom(t *testing.T) {
	log := zerolog.Nop()
	l := NewLink(&log, "")
	head := make([]byte, 8)
	if !l.TryWrite(head, nil, nil) {
		t.Fatal("no room in an empty queue")
	}
	if !l.Write(head, nil, make([]byte, inQueueCapacity-2*len(head))) {
		t.Fatal("the queue takes less than its capacity")
	}
	start := time.Now()
	if l.TryWrite(head, nil, nil) {
		t.Error("a full queue took a message")
	}
	if took := time.Since(start); took >= inWriteWait/2 {
		t.Errorf("TryWrite waited %v", took)
	}
}

// linkPlatform gives the session its link. A session that is reset and
// admitted uses no other hook.
type linkPlatform struct {
	osservices.Platform
	*Link
}

func (linkPlatform) NowMS() int64          { return time.Now().UnixMilli() }
func (linkPlatform) FillRandom(b []byte)   { b[0]++ }
func (linkPlatform) StateChanged()         {}
func (p linkPlatform) SessionEnded(string) { p.Link.SessionEnded() }
func (p linkPlatform) ResetTransport()     { p.Link.ResetTransport() }
func (p linkPlatform) Write(envelope, head, body []byte) bool {
	return p.Link.Write(envelope, head, body)
}
func (p linkPlatform) TryWrite(envelope, head, body []byte) bool {
	return p.Link.TryWrite(envelope, head, body)
}

func TestFailedWriteEndsOnlyItsOwnSession(t *testing.T) {
	log := zerolog.Nop()
	l := NewLink(&log, "")
	l.SetSession(osservices.New(linkPlatform{Link: l}, osservices.Settings{}))
	admit := func() uint64 {
		l.session.USBReset()
		l.session.TransportDrained()
		return l.generation
	}
	old := admit()
	current := admit()
	l.Write(make([]byte, 8), nil, nil)

	l.writeFailed(old)
	if !l.session.Reading() {
		t.Error("a write of the earlier session ended the next session")
	}
	if len(l.queue) != 8 {
		t.Errorf("%d bytes stay queued, want 8", len(l.queue))
	}

	l.writeFailed(current)
	if l.session.Reading() {
		t.Error("the session goes on after its own write failed")
	}
	if len(l.queue) != 0 {
		t.Errorf("%d bytes stay queued after the session ended", len(l.queue))
	}
}
