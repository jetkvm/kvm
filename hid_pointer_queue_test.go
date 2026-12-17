package kvm

import (
	"encoding/binary"
	"fmt"
	"reflect"
	"testing"

	"github.com/jetkvm/kvm/internal/hidrpc"
	"github.com/pion/webrtc/v4"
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

// runPointerQueue queues msgs and handles them the way handlePointerQueue
// does, returning what would reach onHidMessage. Messages in prior are
// handled first with nothing queued behind them, to set up the reader state.
func runPointerQueue(prior []hidQueueMessage, msgs ...hidQueueMessage) []string {
	queue := make(chan hidQueueMessage, len(msgs))
	r := pointerQueueReader{queue: queue}
	for _, msg := range prior {
		r.coalesce(msg)
	}
	for _, msg := range msgs {
		queue <- msg
	}
	var handled []string
	for {
		msg, ok := r.held()
		if !ok {
			if len(queue) == 0 {
				return handled
			}
			msg = <-queue
		}
		handled = append(handled, describeHidMsg(r.coalesce(msg)))
	}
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
			name:  "paste message is never coalesced",
			prior: moving,
			in:    []hidQueueMessage{absMsg(1, 0), paste, absMsg(3, 0)},
			want:  []hidQueueMessage{absMsg(1, 0), paste, absMsg(3, 0)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := runPointerQueue(tt.prior, tt.in...)
			want := describeAll(tt.want...)
			if len(got) == 0 && len(want) == 0 {
				return
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("handled %v, want %v", got, want)
			}
		})
	}
}
