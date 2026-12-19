package ffs

import (
	"bytes"
	"errors"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// Use the kernel's AIO and eventfd implementations. A shorter second
// transfer must consume its own notification and leave no old bytes.
func TestReadCompletion(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	fd := int(file.Fd())
	reader, err := newAIOReader(fd)
	if errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EPERM) {
		t.Skipf("kernel AIO unavailable: %v", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer reader.close()
	// Deadlines require Go to register the eventfd with its poller.
	if err := reader.ready.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("eventfd does not support polling: %v", err)
	}
	f := Function{out: fd, reader: reader}
	for _, data := range [][]byte{bytes.Repeat([]byte{0xab}, readCapacity), []byte("short"), nil} {
		if err := file.Truncate(0); err != nil {
			t.Fatal(err)
		}
		if _, err := file.WriteAt(data, 0); err != nil {
			t.Fatal(err)
		}
		buf := bytes.Repeat([]byte{0xcc}, readCapacity)
		n, err := f.Read(buf)
		if err != nil || n != len(data) || !bytes.Equal(buf[:n], data) {
			t.Fatalf("read %d bytes, want %d, err=%v", n, len(data), err)
		}
		if n < len(buf) && buf[n] != 0xcc {
			t.Fatal("read copied beyond the completed transfer")
		}
		fds := []unix.PollFd{{Fd: int32(reader.ready.Fd()), Events: unix.POLLIN}}
		if count, err := unix.Poll(fds, 0); err != nil || count != 0 {
			t.Fatalf("completion still pending after read: %d, %v", count, err)
		}
	}
}
