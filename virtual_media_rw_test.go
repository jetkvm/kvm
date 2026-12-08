package kvm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOnlyDiskMountsCanBeReadWrite(t *testing.T) {
	if err := rpcMountWithStorage("disk.iso", CDROM, true); err == nil || !strings.Contains(err.Error(), "read-write") {
		t.Fatalf("err = %v, want a read-write error", err)
	}
}

func TestDeleteRefusedWhileMountedReadWrite(t *testing.T) {
	virtualMediaStateMutex.Lock()
	saved := currentVirtualMediaState
	currentVirtualMediaState = &VirtualMediaState{Source: Storage, Mode: Disk, Writable: true, Filename: "disk.img"}
	virtualMediaStateMutex.Unlock()
	t.Cleanup(func() { currentVirtualMediaState = saved })

	if err := rpcDeleteStorageFile("disk.img"); err == nil || !strings.Contains(err.Error(), "read-write") {
		t.Fatalf("err = %v, want a read-write error", err)
	}
	if err := errIfMountedReadWriteLocked("other.img"); err != nil {
		t.Errorf("another file was refused: %v", err)
	}
}

func TestFlushOnlyAfterWritesAndStop(t *testing.T) {
	img := filepath.Join(t.TempDir(), "disk.img")
	if err := os.WriteFile(img, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	flushed := make(chan string, 8)
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		flushWhileChanged(img, 5*time.Millisecond, func(p string) error { flushed <- p; return nil }, stop)
		close(done)
	}()

	expect := func(want bool) {
		t.Helper()
		select {
		case <-flushed:
			if !want {
				t.Fatal("flushed without a write")
			}
		case <-time.After(100 * time.Millisecond):
			if want {
				t.Fatal("a write was not flushed")
			}
		}
	}
	expect(false)
	later := time.Now().Add(time.Second)
	if err := os.Chtimes(img, later, later); err != nil {
		t.Fatal(err)
	}
	expect(true)
	expect(false)

	close(stop)
	<-done
}

func TestAccessChangeReconnectsOnce(t *testing.T) {
	saved, savedReconnect := hostDisk.known, reconnectUSB
	t.Cleanup(func() { hostDisk.known, reconnectUSB = saved, savedReconnect })
	reconnects := 0
	reconnectUSB = func() { reconnects++ }
	hostDisk.known = false

	set := func() error { return nil }
	_ = noteDiskMount(false, set) // unknown to the host: no reconnect
	_ = noteDiskMount(false, set) // unchanged: no reconnect
	_ = noteDiskMount(true, set)  // read-write to read-only: reconnect
	_ = noteDiskMount(true, set)
	if reconnects != 1 {
		t.Errorf("reconnects = %d, want 1", reconnects)
	}
}
