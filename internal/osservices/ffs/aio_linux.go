package ffs

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Linux native AIO for bulk transfers. The reader waits for a completion
// notification. The writer can cancel a transfer if the host stops reading.

const (
	iocbCmdPread  = 0
	iocbCmdPwrite = 1
	iocbFlagResfd = 1 // IOCB_FLAG_RESFD in linux/aio_abi.h
)

// iocb is struct iocb (64 bytes, little-endian layout of aio_key and
// aio_rw_flags).
type iocb struct {
	data      uint64
	key       uint32
	rwFlags   uint32
	opcode    uint16
	reqprio   int16
	fildes    uint32
	buf       uint64
	nbytes    uint64
	offset    int64
	reserved2 uint64
	flags     uint32
	resfd     uint32
}

// ioEvent is struct io_event.
type ioEvent struct {
	data uint64
	obj  uint64
	res  int64
	res2 int64
}

// ErrTimeout is a transfer that did not complete in time and was cancelled.
var ErrTimeout = errors.New("ffs: transfer timed out")

// aioEndpoint runs one transfer at a time on an endpoint file.
type aioEndpoint struct {
	mu    sync.Mutex
	ctx   uintptr
	fd    int
	buf   []byte
	ready *os.File
	// abandoned holds the context and the buffer of each request that the
	// kernel did not give back after a cancel. The kernel can still use
	// the buffer and can still complete the request in that context, so
	// both stay until the endpoint closes.
	abandoned []abandonedRequest
}

type abandonedRequest struct {
	ctx uintptr
	buf []byte
}

func newAIOEndpoint(fd int, size int) (*aioEndpoint, error) {
	var ctx uintptr
	if _, _, errno := unix.Syscall(unix.SYS_IO_SETUP, 1, uintptr(unsafe.Pointer(&ctx)), 0); errno != 0 {
		return nil, fmt.Errorf("io_setup: %w", errno)
	}
	return &aioEndpoint{ctx: ctx, fd: fd, buf: make([]byte, size)}, nil
}

// On a single-core KVM, a blocking FunctionFS read can hold Go's only
// processor until the runtime takes it back. A nonblocking eventfd lets
// Go's poller park the reader so input and video handlers can run.
func newAIOReader(fd int) (*aioEndpoint, error) {
	e, err := newAIOEndpoint(fd, readCapacity)
	if err != nil {
		return nil, err
	}
	notify, err := unix.Eventfd(0, unix.EFD_NONBLOCK|unix.EFD_CLOEXEC)
	if err != nil {
		e.close()
		return nil, fmt.Errorf("eventfd: %w", err)
	}
	e.ready = os.NewFile(uintptr(notify), "ffs-out-completion")
	return e, nil
}

func (e *aioEndpoint) close() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.ctx != 0 {
		_, _, _ = unix.Syscall(unix.SYS_IO_DESTROY, e.ctx, 0, 0)
		e.ctx = 0
	}
	for _, request := range e.abandoned {
		_, _, _ = unix.Syscall(unix.SYS_IO_DESTROY, request.ctx, 0, 0)
	}
	e.abandoned = nil
	if e.ready != nil {
		_ = e.ready.Close()
		e.ready = nil
	}
}

// abandon leaves the request in flight to the kernel: the endpoint takes a
// new context and a new buffer, and keeps the old ones. The caller holds mu.
func (e *aioEndpoint) abandon() error {
	var ctx uintptr
	if _, _, errno := unix.Syscall(unix.SYS_IO_SETUP, 1, uintptr(unsafe.Pointer(&ctx)), 0); errno != 0 {
		return fmt.Errorf("io_setup: %w", errno)
	}
	e.abandoned = append(e.abandoned, abandonedRequest{ctx: e.ctx, buf: e.buf})
	e.ctx = ctx
	e.buf = make([]byte, len(e.buf))
	return nil
}

// getEvent waits up to timeout (forever when negative) for the completion of
// the one request in flight.
func (e *aioEndpoint) getEvent(timeout time.Duration) (ioEvent, bool, error) {
	var event ioEvent
	var ts *unix.Timespec
	if timeout >= 0 {
		t := unix.NsecToTimespec(int64(timeout))
		ts = &t
	}
	for {
		n, _, errno := unix.Syscall6(unix.SYS_IO_GETEVENTS, e.ctx, 1, 1,
			uintptr(unsafe.Pointer(&event)), uintptr(unsafe.Pointer(ts)), 0)
		if errno == unix.EINTR {
			continue
		}
		if errno != 0 {
			return event, false, fmt.Errorf("io_getevents: %w", errno)
		}
		return event, n == 1, nil
	}
}

// transfer runs one read or write of data (a write copies it first) and
// waits up to timeout; on a timeout it cancels the request and reaps it.
func (e *aioEndpoint) transfer(opcode uint16, data []byte, timeout time.Duration) (int, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.ctx == 0 {
		return 0, errors.New("ffs: endpoint closed")
	}
	if len(data) > len(e.buf) {
		return 0, fmt.Errorf("ffs: transfer of %d bytes above %d", len(data), len(e.buf))
	}
	if opcode == iocbCmdPwrite {
		copy(e.buf, data)
	}
	cb := iocb{opcode: opcode, fildes: uint32(e.fd), nbytes: uint64(len(data))}
	if len(data) > 0 {
		cb.buf = uint64(uintptr(unsafe.Pointer(&e.buf[0])))
	} else {
		cb.buf = uint64(uintptr(unsafe.Pointer(&e.buf[:1][0])))
	}
	notify := e.ready != nil && timeout < 0
	if notify {
		cb.flags = iocbFlagResfd
		cb.resfd = uint32(e.ready.Fd())
	}
	cbs := [1]*iocb{&cb}
	if n, _, errno := unix.Syscall(unix.SYS_IO_SUBMIT, e.ctx, 1, uintptr(unsafe.Pointer(&cbs[0]))); errno != 0 {
		return 0, fmt.Errorf("io_submit: %w", errno)
	} else if n != 1 {
		return 0, errors.New("ffs: io_submit did not queue the request")
	}
	if notify {
		// One request is in flight. Even if the notification fails, reap
		// the result before the next transfer can reuse the buffer.
		var count [8]byte
		_, _ = e.ready.Read(count[:])
	}
	event, done, err := e.getEvent(timeout)
	if err == nil && !done {
		var result ioEvent
		_, _, _ = unix.Syscall(unix.SYS_IO_CANCEL, e.ctx, uintptr(unsafe.Pointer(&cb)), uintptr(unsafe.Pointer(&result)))
		// The cancelled request completes; reap it before the buffer is
		// used again.
		event, done, err = e.getEvent(2 * time.Second)
		if err == nil && !done {
			err = errors.New("ffs: a cancelled transfer did not complete")
			if abandonErr := e.abandon(); abandonErr != nil {
				err = fmt.Errorf("%w, and the endpoint cannot go on: %w", err, abandonErr)
			}
		}
		if err == nil {
			err = ErrTimeout
		}
	}
	runtime.KeepAlive(&cb)
	if err != nil {
		if errors.Is(err, ErrTimeout) && event.res > 0 {
			return int(event.res), err
		}
		return 0, err
	}
	if event.res < 0 {
		return 0, unix.Errno(-event.res)
	}
	if opcode == iocbCmdPread {
		copy(data, e.buf[:event.res])
	}
	return int(event.res), nil
}
