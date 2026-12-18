package kvm

import (
	"encoding/binary"
	"fmt"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jetkvm/kvm/internal/hidrpc"
	"github.com/pion/webrtc/v4"
	"github.com/rs/zerolog"
)

func absFrame(x, y int, buttons byte) []byte {
	frame := make([]byte, absPointerReportLen)
	frame[0] = byte(hidrpc.TypePointerReport)
	binary.BigEndian.PutUint32(frame[1:5], uint32(x))
	binary.BigEndian.PutUint32(frame[5:9], uint32(y))
	frame[9] = buttons
	return frame
}

func hidMsg(frame []byte) hidQueueMessage {
	return hidQueueMessage{DataChannelMessage: webrtc.DataChannelMessage{Data: frame}}
}

func absMsg(x int, buttons byte) hidQueueMessage { return hidMsg(absFrame(x, x, buttons)) }
func relMsg(dx int8, buttons byte) hidQueueMessage {
	return hidMsg([]byte{byte(hidrpc.TypeMouseReport), byte(dx), 0, buttons})
}
func wheelMsg(dy int8) hidQueueMessage {
	return hidMsg([]byte{byte(hidrpc.TypeWheelReport), byte(dy), 0})
}

func describeHidMsg(msg hidQueueMessage) string {
	if buttons, ok := absPointerButtons(msg); ok {
		return fmt.Sprintf("abs(%d,b%d)", binary.BigEndian.Uint32(msg.Data[1:5]), buttons)
	}
	return fmt.Sprintf("%x", msg.Data)
}

// runPointerQueue runs handlePointerQueue on s and queue until it returns and
// returns what it passed on, in order. stop, if set, runs once the worker is
// started. A worker that has not returned after 5 s fails the test.
func runPointerQueue(t *testing.T, s *Session, queue <-chan hidQueueMessage, stop func()) []string {
	t.Helper()
	var handled []string
	exited := make(chan struct{})
	go func() {
		s.handlePointerQueue(queue, func(msg hidQueueMessage, _ *Session) {
			handled = append(handled, describeHidMsg(msg))
		})
		close(exited)
	}()
	if stop != nil {
		stop()
	}
	select {
	case <-exited:
	case <-time.After(5 * time.Second):
		s.close()
		<-exited
		t.Fatal("pointer queue worker did not return")
	}
	return handled
}

// coalescePointerQueue queues msgs, closes the queue and runs
// handlePointerQueue over it, so the result does not depend on scheduling and
// the worker must return on its own once the closed queue is drained. The
// first message has no handled report before it, so it is passed on as is.
func coalescePointerQueue(t *testing.T, msgs ...hidQueueMessage) []string {
	t.Helper()
	queue := make(chan hidQueueMessage, len(msgs))
	for _, msg := range msgs {
		queue <- msg
	}
	close(queue)
	return runPointerQueue(t, &Session{done: make(chan struct{})}, queue, nil)
}

func describeAll(msgs ...hidQueueMessage) []string {
	out := make([]string, len(msgs))
	for i, msg := range msgs {
		out[i] = describeHidMsg(msg)
	}
	return out
}

func TestPointerQueueCoalescing(t *testing.T) {
	moving := []hidQueueMessage{absMsg(0, 0)}
	dragging := []hidQueueMessage{absMsg(0, 1)}
	malformed := hidMsg(absFrame(7, 7, 0)[:absPointerReportLen-1])
	keyboard := hidMsg([]byte{byte(hidrpc.TypeKeypressReport), 4, 1})
	paste := hidQueueMessage{DataChannelMessage: absMsg(2, 0).DataChannelMessage, paste: &pasteRun{}}

	// prior is queued ahead of in. With nothing handled before it, it is
	// passed on as is and sets the reader state for in.
	tests := []struct {
		name  string
		prior []hidQueueMessage
		in    []hidQueueMessage
		want  []hidQueueMessage
	}{
		{name: "empty", prior: moving},
		{name: "single report", prior: moving, in: []hidQueueMessage{absMsg(1, 0)}, want: []hidQueueMessage{absMsg(1, 0)}},
		{
			name:  "same buttons run collapses to last",
			prior: moving,
			in:    []hidQueueMessage{absMsg(1, 0), absMsg(2, 0), absMsg(3, 0), absMsg(4, 0)},
			want:  []hidQueueMessage{absMsg(4, 0)},
		},
		{
			name:  "held buttons run collapses to last",
			prior: dragging,
			in:    []hidQueueMessage{absMsg(1, 1), absMsg(2, 1), absMsg(3, 1)},
			want:  []hidQueueMessage{absMsg(3, 1)},
		},
		{
			name: "first report is handled as is",
			in:   []hidQueueMessage{absMsg(1, 0), absMsg(2, 0), absMsg(3, 0)},
			want: []hidQueueMessage{absMsg(1, 0), absMsg(3, 0)},
		},
		{
			name:  "press and release keep their position",
			prior: moving,
			in: []hidQueueMessage{
				absMsg(1, 0), absMsg(2, 0),
				absMsg(3, 1), absMsg(4, 1), absMsg(5, 1),
				absMsg(6, 0), absMsg(7, 0), absMsg(8, 0),
			},
			want: []hidQueueMessage{absMsg(2, 0), absMsg(3, 1), absMsg(5, 1), absMsg(6, 0), absMsg(8, 0)},
		},
		{
			name:  "click without movement",
			prior: moving,
			in:    []hidQueueMessage{absMsg(1, 0), absMsg(1, 1), absMsg(1, 0), absMsg(1, 1), absMsg(1, 0)},
			want:  []hidQueueMessage{absMsg(1, 0), absMsg(1, 1), absMsg(1, 0), absMsg(1, 1), absMsg(1, 0)},
		},
		{
			name:  "button change against the previous handled report",
			prior: moving,
			in:    []hidQueueMessage{absMsg(1, 1), absMsg(2, 1)},
			want:  []hidQueueMessage{absMsg(1, 1), absMsg(2, 1)},
		},
		{
			name:  "mixed types stay in order",
			prior: moving,
			in: []hidQueueMessage{
				absMsg(1, 0), absMsg(2, 0), relMsg(3, 0), relMsg(-3, 0),
				absMsg(4, 0), absMsg(5, 0), wheelMsg(1), absMsg(6, 0), keyboard, absMsg(7, 0), absMsg(8, 0),
			},
			want: []hidQueueMessage{
				absMsg(2, 0), relMsg(3, 0), relMsg(-3, 0),
				absMsg(4, 0), absMsg(5, 0), wheelMsg(1), absMsg(6, 0), keyboard, absMsg(7, 0), absMsg(8, 0),
			},
		},
		{
			name:  "relative reports are never coalesced",
			prior: moving,
			in:    []hidQueueMessage{relMsg(1, 0), relMsg(1, 0), relMsg(1, 1), relMsg(1, 1)},
			want:  []hidQueueMessage{relMsg(1, 0), relMsg(1, 0), relMsg(1, 1), relMsg(1, 1)},
		},
		{
			name:  "malformed report ends the run",
			prior: moving,
			in:    []hidQueueMessage{absMsg(1, 0), absMsg(2, 0), malformed, absMsg(3, 0), absMsg(4, 0)},
			want:  []hidQueueMessage{absMsg(2, 0), malformed, absMsg(3, 0), absMsg(4, 0)},
		},
		{
			// Paste runs are queued on the keyboard queue and never reach the
			// pointer queue; this only covers the defensive guard.
			name:  "paste message is never coalesced",
			prior: moving,
			in:    []hidQueueMessage{absMsg(1, 0), paste, absMsg(3, 0)},
			want:  []hidQueueMessage{absMsg(1, 0), paste, absMsg(3, 0)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := coalescePointerQueue(t, slices.Concat(tt.prior, tt.in)...)
			want := describeAll(slices.Concat(tt.prior, tt.want)...)
			if len(got) == 0 && len(want) == 0 {
				return
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("handled %v, want %v", got, want)
			}
		})
	}
}

// TestPointerQueueStopsOnDone checks that the pointer queue worker returns once
// the session is done, both while it waits for a message and before it
// handles one that is already queued.
func TestPointerQueueStopsOnDone(t *testing.T) {
	t.Run("waiting", func(t *testing.T) {
		s := &Session{done: make(chan struct{})}
		if got := runPointerQueue(t, s, make(chan hidQueueMessage), s.close); len(got) != 0 {
			t.Fatalf("handled %v, want nothing", got)
		}
	})
	t.Run("queued", func(t *testing.T) {
		s := &Session{done: make(chan struct{})}
		s.close()
		queue := make(chan hidQueueMessage, 2)
		queue <- absMsg(1, 0)
		queue <- absMsg(2, 0)
		if got := runPointerQueue(t, s, queue, nil); len(got) != 0 {
			t.Fatalf("handled %v, want nothing", got)
		}
	})
}

// TestPointerQueueWiredInNewSession checks that a session runs the
// coalescing worker on its pointer queue: moves queued while one is being
// written collapse to the newest.
func TestPointerQueueWiredInNewSession(t *testing.T) {
	writes := make(chan int, 8)
	release := make(chan struct{})
	original := hidAbsMouseReport
	hidAbsMouseReport = func(x, _ int, _ uint8) error {
		writes <- x
		if x == 0 {
			<-release
		}
		return nil
	}
	t.Cleanup(func() { hidAbsMouseReport = original })

	session, err := newSession(SessionConfig{})
	if err != nil {
		t.Fatal(err)
	}
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(func() {
		unblock()
		session.close()
		_ = session.peerConnection.Close()
	})

	log := zerolog.Nop()
	handle := getOnHidMessageHandler(session, &log, "hidrpc")
	next := func() int {
		t.Helper()
		select {
		case x := <-writes:
			return x
		case <-time.After(5 * time.Second):
			t.Fatal("pointer report was never written")
			return 0
		}
	}

	handle(webrtc.DataChannelMessage{Data: absFrame(0, 0, 0)})
	got := []int{next()}
	// The worker is now writing x=0; queue three moves behind it.
	for x := 1; x <= 3; x++ {
		handle(webrtc.DataChannelMessage{Data: absFrame(x, x, 0)})
	}
	unblock()
	for got[len(got)-1] != 3 {
		got = append(got, next())
	}
	if want := []int{0, 3}; !reflect.DeepEqual(got, want) {
		t.Fatalf("wrote x=%v, want %v", got, want)
	}
}
