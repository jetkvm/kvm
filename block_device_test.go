package kvm

import "testing"

// A read that finds no mounted image must release the state lock, otherwise the
// next mount/unmount (write lock) blocks forever.
func TestRemoteImageBackendReadAtUnmountedReleasesLock(t *testing.T) {
	virtualMediaStateMutex.Lock()
	saved := currentVirtualMediaState
	currentVirtualMediaState = nil
	virtualMediaStateMutex.Unlock()
	t.Cleanup(func() {
		virtualMediaStateMutex.Lock()
		currentVirtualMediaState = saved
		virtualMediaStateMutex.Unlock()
	})

	if _, err := (remoteImageBackend{}).ReadAt(make([]byte, 512), 0); err == nil {
		t.Fatal("ReadAt with no mounted image: expected error, got nil")
	}

	if !virtualMediaStateMutex.TryLock() {
		// Drop the leaked read lock so the cleanup and later tests don't hang.
		virtualMediaStateMutex.RUnlock()
		t.Fatal("virtualMediaStateMutex still held after ReadAt returned on unmounted image")
	}
	virtualMediaStateMutex.Unlock()
}
