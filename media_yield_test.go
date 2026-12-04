package kvm

import (
	"runtime"
	"testing"
	"time"

	"github.com/pion/interceptor"
	"github.com/pion/rtp"
)

func TestGoroutinesRunBetweenVideoPackets(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))

	const packetCost = time.Millisecond
	encrypt := interceptor.RTPWriterFunc(func(*rtp.Header, []byte, interceptor.Attributes) (int, error) {
		for start := time.Now(); time.Since(start) < packetCost; {
		}
		return 0, nil
	})
	writer := (&yieldAfterPacket{}).BindLocalStream(&interceptor.StreamInfo{MimeType: "video/H264"}, encrypt)

	const wakeups = 10
	const interval = 7 * time.Millisecond
	lateness := make(chan time.Duration, wakeups)
	go func() {
		for range wakeups {
			due := time.Now().Add(interval)
			time.Sleep(interval)
			lateness <- time.Since(due)
		}
	}()

	for start := time.Now(); time.Since(start) < (wakeups+2)*interval; {
		_, _ = writer.Write(&rtp.Header{}, nil, nil)
	}

	var worst time.Duration
	for range wakeups {
		select {
		case d := <-lateness:
			worst = max(worst, d)
		case <-time.After(time.Second):
			t.Fatal("the waiting goroutine did not run")
		}
	}
	if worst > 8*packetCost {
		t.Fatalf("a goroutine waited %v for the processor while video packets were sent at %v each", worst, packetCost)
	}
}
