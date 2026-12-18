package kvm

import "github.com/jetkvm/kvm/internal/hidrpc"

// absPointerReportLen is the wire length of a well-formed absolute pointer
// report: type byte, 4-byte X, 4-byte Y, buttons byte.
const absPointerReportLen = 10

// absPointerButtons returns the buttons byte of a well-formed absolute
// pointer report. Anything else (relative mouse, wheel, malformed, paste)
// reports ok=false and is never coalesced.
func absPointerButtons(msg hidQueueMessage) (buttons byte, ok bool) {
	data := msg.Data
	if msg.paste != nil || len(data) != absPointerReportLen || hidrpc.MessageType(data[0]) != hidrpc.TypePointerReport {
		return 0, false
	}
	return data[absPointerReportLen-1], true
}

// pointerQueueReader drops absolute pointer reports that are already
// superseded by the reports queued directly behind them. Absolute reports are
// state (x, y, buttons), so a newer report with the same buttons replaces an
// older one. Everything else is handled once, in arrival order: button
// changes, relative mouse deltas, wheel and malformed reports are never
// dropped or moved.
type pointerQueueReader struct {
	queue <-chan hidQueueMessage

	// next is a message taken from the queue that ended a coalesced run; it
	// is handled before the queue is read again.
	next    hidQueueMessage
	hasNext bool

	// lastButtons is the buttons byte of the previous handled message when
	// that message was an absolute pointer report (lastWasAbs).
	lastButtons byte
	lastWasAbs  bool
}

// held returns the message that ended the previous coalesced run, if any.
func (r *pointerQueueReader) held() (hidQueueMessage, bool) {
	if !r.hasNext {
		return hidQueueMessage{}, false
	}
	msg := r.next
	r.next, r.hasNext = hidQueueMessage{}, false
	return msg, true
}

// coalesce returns the message to handle in place of msg. When msg is an
// absolute pointer report with the same buttons as the previous handled
// absolute report, it takes queued messages without blocking while each is
// an absolute report with those buttons, and returns the last one. The
// message that ends the run is kept for held. A report that changes the
// buttons, or follows any other message, is returned as is, so presses and
// releases keep their exact position.
func (r *pointerQueueReader) coalesce(msg hidQueueMessage) hidQueueMessage {
	buttons, ok := absPointerButtons(msg)
	if ok && r.lastWasAbs && buttons == r.lastButtons {
	drain:
		for {
			select {
			case queued, open := <-r.queue:
				if !open {
					break drain
				}
				if b, ok := absPointerButtons(queued); !ok || b != buttons {
					r.next, r.hasNext = queued, true
					break drain
				}
				msg = queued
			default:
				break drain
			}
		}
	}
	r.lastButtons, r.lastWasAbs = buttons, ok
	return msg
}

// handlePointerQueue is handleHidQueue for the pointer queue: it passes each
// message to handle, but when the host reads reports slower than the browser
// sends them, it passes on the newest queued position instead of replaying
// every stale one in order. It returns once s.done or the queue is closed.
func (s *Session) handlePointerQueue(queue <-chan hidQueueMessage, handle func(hidQueueMessage, *Session)) {
	r := pointerQueueReader{queue: queue}
	for {
		select {
		case <-s.done:
			return
		default:
		}

		msg, ok := r.held()
		if !ok {
			select {
			case <-s.done:
				return
			case msg, ok = <-queue:
				if !ok {
					return
				}
			}
		}
		handle(r.coalesce(msg), s)
	}
}
