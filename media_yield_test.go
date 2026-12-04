package kvm

import (
	"runtime"
	"sync/atomic"
	"testing"

	"github.com/pion/interceptor"
	"github.com/pion/rtp"
)

func TestWaitingGoroutineRunsBetweenVideoPacketWrites(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))

	send := interceptor.RTPWriterFunc(func(*rtp.Header, []byte, interceptor.Attributes) (int, error) {
		return 0, nil
	})
	writer := (&yieldAfterPacket{}).BindLocalStream(&interceptor.StreamInfo{MimeType: "video/H264"}, send)

	waiting := make(chan struct{})
	input := make(chan struct{})
	var ran atomic.Bool
	go func() {
		close(waiting)
		<-input
		ran.Store(true)
	}()
	<-waiting

	close(input)
	_, _ = writer.Write(&rtp.Header{}, nil, nil)
	_, _ = writer.Write(&rtp.Header{}, nil, nil)

	if !ran.Load() {
		t.Fatal("a goroutine made runnable before two video packet writes did not run before they returned")
	}
}
