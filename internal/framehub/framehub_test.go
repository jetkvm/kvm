package framehub

import (
	"sync"
	"testing"
	"time"
)

func TestPublishWithoutSubscribersIsNoop(t *testing.T) {
	var h Hub
	h.Publish([]byte{1}, time.Millisecond)
	if h.Count() != 0 {
		t.Fatal("expected no subscribers")
	}
}

func TestFanOutCopiesFrame(t *testing.T) {
	var h Hub
	a, b := h.Subscribe(2), h.Subscribe(2)
	defer a.Close()
	defer b.Close()

	buf := []byte{1, 2, 3}
	h.Publish(buf, 16*time.Millisecond)
	buf[0] = 9 // native layer reusing its buffer must not affect subscribers

	for _, s := range []*Subscription{a, b} {
		f := <-s.C
		if f.Data[0] != 1 || f.Duration != 16*time.Millisecond {
			t.Fatalf("got %v", f)
		}
	}
}

func TestSlowSubscriberDropsInsteadOfBlocking(t *testing.T) {
	var h Hub
	s := h.Subscribe(1)
	defer s.Close()
	for i := 0; i < 5; i++ {
		h.Publish([]byte{byte(i)}, 0)
	}
	if got := s.Dropped(); got != 4 {
		t.Fatalf("dropped = %d, want 4", got)
	}
	if f := <-s.C; f.Data[0] != 0 {
		t.Fatalf("kept frame %d, want oldest (0)", f.Data[0])
	}
}

func TestCloseIsIdempotentAndStopsDelivery(t *testing.T) {
	var h Hub
	s := h.Subscribe(1)
	s.Close()
	s.Close()
	if h.Count() != 0 {
		t.Fatal("expected 0 subscribers")
	}
	h.Publish([]byte{1}, 0) // must not panic on closed channel
	if _, ok := <-s.C; ok {
		t.Fatal("channel should be closed")
	}
}

func TestConcurrentPublishSubscribeClose(t *testing.T) {
	var h Hub
	var wg sync.WaitGroup
	stop := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				h.Publish([]byte{1}, 0)
			}
		}
	}()
	for i := 0; i < 200; i++ {
		s := h.Subscribe(1)
		select {
		case <-s.C:
		case <-time.After(10 * time.Millisecond):
		}
		s.Close()
	}
	close(stop)
	wg.Wait()
}
