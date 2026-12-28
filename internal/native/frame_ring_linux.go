//go:build linux

package native

import (
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

// newSHMRing makes the ring with a close-on-exec descriptor. The native
// process gets its copy through ExtraFiles; no other child process gets one.
func newSHMRing() (*shmRing, error) {
	fd, err := unix.MemfdCreate("jetkvm-vring", unix.MFD_CLOEXEC)
	if err != nil {
		return nil, fmt.Errorf("memfd_create: %w", err)
	}
	if err := unix.Ftruncate(fd, int64(ringTotalBytes)); err != nil {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("ftruncate: %w", err)
	}
	mem, err := unix.Mmap(fd, 0, ringTotalBytes, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
	if err != nil {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("mmap: %w", err)
	}
	ring := &shmRing{
		file: os.NewFile(uintptr(fd), "jetkvm-vring"),
		mem:  mem,
	}
	ring.refs.Store(1)
	ring.initHeader()
	return ring, nil
}

func (r *shmRing) destroy() {
	if r.mem != nil {
		_ = unix.Munmap(r.mem)
		r.mem = nil
	}
	if r.file != nil {
		_ = r.file.Close()
		r.file = nil
	}
}
