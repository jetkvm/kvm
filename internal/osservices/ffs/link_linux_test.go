package ffs

import (
	"testing"
	"time"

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
