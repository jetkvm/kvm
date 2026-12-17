package kvm

import (
	"encoding/binary"
	"sync"
	"testing"
	"time"

	"github.com/jetkvm/kvm/internal/hidrpc"
	"github.com/pion/webrtc/v4"
	"github.com/rs/zerolog"
)

// pointerBacklogWrite is one absolute report as the fake HID gadget wrote it.
type pointerBacklogWrite struct {
	x       int
	buttons uint8
	at      time.Time
}

// runPointerBacklogModel feeds moves at the browser rate into the pointer
// queue through the HID data channel handler, while consume drains it into a
// fake gadget that takes writeTime per report, like a host polling slower than
// the browser sends. Moves dragFrom..dragTo-1 hold the left button. It returns
// the writes and the time the last move was handed to the data channel
// handler.
func runPointerBacklogModel(t *testing.T, consume func(*Session, <-chan hidQueueMessage), moves int, interval, writeTime time.Duration, dragFrom, dragTo int) ([]pointerBacklogWrite, time.Time) {
	t.Helper()
	var (
		mu           sync.Mutex
		writes       []pointerBacklogWrite
		finalWritten = make(chan struct{})
	)
	last := moves - 1
	original := hidAbsMouseReport
	hidAbsMouseReport = func(x, _ int, buttons uint8) error {
		time.Sleep(writeTime)
		mu.Lock()
		defer mu.Unlock()
		writes = append(writes, pointerBacklogWrite{x: x, buttons: buttons, at: time.Now()})
		if x == last {
			close(finalWritten)
		}
		return nil
	}
	t.Cleanup(func() { hidAbsMouseReport = original })

	session := &Session{done: make(chan struct{})}
	session.initQueues()
	queue := session.hidQueue[hidrpc.GetQueueIndex(hidrpc.TypePointerReport)]
	exited := make(chan struct{})
	go func() {
		consume(session, queue)
		close(exited)
	}()

	log := zerolog.Nop()
	handle := getOnHidMessageHandler(session, &log, "hidrpc")
	ticker := time.NewTicker(interval)
	var lastSent time.Time
	for i := range moves {
		<-ticker.C
		var buttons byte
		if i >= dragFrom && i < dragTo {
			buttons = 1
		}
		frame := make([]byte, 10) // type, X, Y, buttons
		frame[0] = byte(hidrpc.TypePointerReport)
		binary.BigEndian.PutUint32(frame[1:5], uint32(i))
		binary.BigEndian.PutUint32(frame[5:9], uint32(i))
		frame[9] = buttons
		lastSent = time.Now()
		handle(webrtc.DataChannelMessage{Data: frame})
	}
	ticker.Stop()

	select {
	case <-finalWritten:
	case <-time.After(10 * time.Second):
		t.Fatal("final position was never written")
	}
	close(session.done)
	<-exited

	mu.Lock()
	defer mu.Unlock()
	return append([]pointerBacklogWrite(nil), writes...), lastSent
}

// TestPointerBacklogModel measures how long the final cursor position takes
// to reach a host that reads 10 ms per report while the browser sends 125 Hz
// moves for one second, with a drag in the middle. FIFO is the shared
// handleHidQueue worker; coalesce is the pointer queue worker.
func TestPointerBacklogModel(t *testing.T) {
	const (
		moves     = 125
		interval  = 8 * time.Millisecond
		writeTime = 10 * time.Millisecond
		dragFrom  = 50
		dragTo    = 75
	)
	consumers := []struct {
		name    string
		consume func(*Session, <-chan hidQueueMessage)
	}{
		{"fifo", (*Session).handleHidQueue},
		{"coalesce", (*Session).handlePointerQueue},
	}
	for _, c := range consumers {
		t.Run(c.name, func(t *testing.T) {
			writes, lastSent := runPointerBacklogModel(t, c.consume, moves, interval, writeTime, dragFrom, dragTo)

			var edges []pointerBacklogWrite
			for i, w := range writes {
				if i > 0 && w.x <= writes[i-1].x {
					t.Fatalf("write %d moved back from x=%d to x=%d", i, writes[i-1].x, w.x)
				}
				if i == 0 || w.buttons != writes[i-1].buttons {
					edges = append(edges, w)
				}
			}
			if len(edges) != 3 || edges[1].x != dragFrom || edges[1].buttons != 1 || edges[2].x != dragTo || edges[2].buttons != 0 {
				t.Fatalf("button edges %+v, want press at x=%d and release at x=%d", edges, dragFrom, dragTo)
			}
			final := writes[len(writes)-1]
			if final.x != moves-1 {
				t.Fatalf("last write at x=%d, want x=%d", final.x, moves-1)
			}
			t.Logf("RESULT consumer=%s moves=%d writes=%d final_cursor_lag=%s",
				c.name, moves, len(writes), final.at.Sub(lastSent).Round(time.Millisecond))
		})
	}
}
