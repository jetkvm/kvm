package kvm

import (
	"testing"
	"time"
)

func TestRemoteImageBackendReadsWhileAnUnmountHoldsTheState(t *testing.T) {
	origin := newTestImageOrigin(t, 4*httpCacheBlockSize)
	reader := origin.mount(t)
	saved := httpRangeReader.Swap(reader)
	t.Cleanup(func() { httpRangeReader.Store(saved) })

	virtualMediaStateMutex.Lock()
	defer virtualMediaStateMutex.Unlock()

	read := func() error {
		result := make(chan error, 1)
		go func() {
			_, err := remoteImageBackend{}.ReadAt(make([]byte, 4096), 0)
			result <- err
		}()
		select {
		case err := <-result:
			return err
		case <-time.After(5 * time.Second):
			t.Fatal("the read waits for the state lock, and an eject would wait for the read")
			return nil
		}
	}

	if err := read(); err != nil {
		t.Errorf("read of a mounted image: %v", err)
	}
	httpRangeReader.Store(nil)
	if err := read(); err == nil {
		t.Error("read without a mounted image succeeded")
	}
}
