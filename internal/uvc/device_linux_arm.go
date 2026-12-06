//go:build linux && arm

package uvc

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"
	"unsafe"

	"github.com/jetkvm/kvm/internal/logging"
	"golang.org/x/sys/unix"
)

var logger = logging.GetSubsystemLogger("camera")

const (
	iocWrite = 1
	iocRead  = 2

	v4l2EventPrivateStart = 0x08000000
	eventConnect          = v4l2EventPrivateStart + 0
	eventDisconnect       = v4l2EventPrivateStart + 1
	eventStreamOn         = v4l2EventPrivateStart + 2
	eventStreamOff        = v4l2EventPrivateStart + 3
	eventSetup            = v4l2EventPrivateStart + 4
	eventData             = v4l2EventPrivateStart + 5

	bufTypeVideoOutput = 2
	memoryMMAP         = 1
	fieldNone          = 1
	pixFmtMJPEG        = 'M' | 'J'<<8 | 'P'<<16 | 'G'<<24

	sizeEvent        = 128
	sizeSubscription = 32
	sizeFormat       = 204
	sizeReqBufs      = 20
	sizeBuffer       = 68
	sizeResponse     = 64
)

func ioc(dir, typ, nr, size uintptr) uintptr {
	return dir<<30 | size<<16 | typ<<8 | nr
}

var (
	vidiocSFmt           = ioc(iocRead|iocWrite, 'V', 5, sizeFormat)
	vidiocReqBufs        = ioc(iocRead|iocWrite, 'V', 8, sizeReqBufs)
	vidiocQueryBuf       = ioc(iocRead|iocWrite, 'V', 9, sizeBuffer)
	vidiocQBuf           = ioc(iocRead|iocWrite, 'V', 15, sizeBuffer)
	vidiocDQBuf          = ioc(iocRead|iocWrite, 'V', 17, sizeBuffer)
	vidiocStreamOn       = ioc(iocWrite, 'V', 18, 4)
	vidiocStreamOff      = ioc(iocWrite, 'V', 19, 4)
	vidiocDQEvent        = ioc(iocRead, 'V', 89, sizeEvent)
	vidiocSubscribeEvent = ioc(iocWrite, 'V', 90, sizeSubscription)
	uvciocSendResponse   = ioc(iocWrite, 'U', 1, sizeResponse)
)

type Device struct {
	cfg  Config
	fd   int
	wake int
	ctl  *controls
	slot frameSlot

	mu        sync.Mutex
	closed    bool
	streaming bool
	stream    Stream

	buffers    [][]byte
	free       []int
	lastQueued time.Time
}

func Open(cfg Config) (*Device, error) {
	if len(cfg.Frames) == 0 {
		return nil, errors.New("uvc: no frames")
	}
	fd, err := unix.Open(cfg.Path, unix.O_RDWR|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("uvc: open %s: %w", cfg.Path, err)
	}
	wake, err := unix.Eventfd(0, unix.EFD_NONBLOCK|unix.EFD_CLOEXEC)
	if err != nil {
		unix.Close(fd)
		return nil, err
	}
	d := &Device{cfg: cfg, fd: fd, wake: wake, ctl: newControls(cfg.Frames, cfg.MaxPayload)}
	for _, ev := range []uint32{eventConnect, eventDisconnect, eventStreamOn, eventStreamOff, eventData, eventSetup} {
		var sub [sizeSubscription]byte
		binary.LittleEndian.PutUint32(sub[0:], ev)
		if err := ioctl(fd, vidiocSubscribeEvent, unsafe.Pointer(&sub[0])); err != nil {
			d.close()
			return nil, fmt.Errorf("uvc: subscribe event %#x: %w", ev, err)
		}
	}
	return d, nil
}

const keepAliveInterval = time.Second

func (s *frameSlot) count(queued, repeated bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if queued {
		s.stats.Queued++
	}
	if repeated {
		s.stats.Repeated++
	}
}

func (d *Device) close() {
	d.mu.Lock()
	d.closed = true
	unix.Close(d.wake)
	d.mu.Unlock()
	unix.Close(d.fd)
}

func (d *Device) PushFrame(jpeg []byte) {
	d.mu.Lock()
	stream, streaming := d.stream, d.streaming
	d.mu.Unlock()
	if d.slot.push(jpeg, stream, streaming) {
		d.notify()
	}
}

func (d *Device) notify() {
	var one [8]byte
	binary.LittleEndian.PutUint64(one[:], 1)
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.closed {
		_, _ = unix.Write(d.wake, one[:])
	}
}

func (d *Device) Stats() Stats {
	s := d.slot.snapshot()
	d.mu.Lock()
	s.Streaming, s.Stream = d.streaming, d.stream
	d.mu.Unlock()
	return s
}

func (d *Device) Run(ctx context.Context) error {
	defer d.close()
	defer d.stopStreaming()

	ep, err := unix.EpollCreate1(unix.EPOLL_CLOEXEC)
	if err != nil {
		return fmt.Errorf("uvc: epoll: %w", err)
	}
	if err := unix.SetNonblock(ep, true); err != nil {
		unix.Close(ep)
		return fmt.Errorf("uvc: epoll nonblock: %w", err)
	}
	ready := os.NewFile(uintptr(ep), "uvc-epoll")
	defer ready.Close()
	readyConn, err := ready.SyscallConn()
	if err != nil {
		return fmt.Errorf("uvc: epoll poller: %w", err)
	}
	for _, reg := range []struct {
		fd     int
		events uint32
	}{
		{d.fd, unix.EPOLLPRI | unix.EPOLLOUT | unix.EPOLLET},
		{d.wake, unix.EPOLLIN},
	} {
		ev := unix.EpollEvent{Events: reg.events, Fd: int32(reg.fd)}
		if err := unix.EpollCtl(ep, unix.EPOLL_CTL_ADD, reg.fd, &ev); err != nil {
			return fmt.Errorf("uvc: epoll add: %w", err)
		}
	}
	stop := context.AfterFunc(ctx, d.notify)
	defer stop()

	events := make([]unix.EpollEvent, 2)
	for ctx.Err() == nil {
		now := time.Now()
		deadline := now.Add(keepAliveInterval)
		if keepAlive := d.lastQueued.Add(keepAliveInterval); d.isStreaming() && keepAlive.After(now) {
			deadline = keepAlive
		}
		if err := ready.SetReadDeadline(deadline); err != nil {
			return fmt.Errorf("uvc: epoll deadline: %w", err)
		}
		var n int
		var waitErr error
		err := readyConn.Read(func(uintptr) bool {
			n, waitErr = unix.EpollWait(ep, events, 0)
			return n > 0 || (waitErr != nil && !errors.Is(waitErr, unix.EINTR))
		})
		if err != nil && !errors.Is(err, os.ErrDeadlineExceeded) {
			return fmt.Errorf("uvc: epoll wait: %w", err)
		}
		if waitErr != nil && !errors.Is(waitErr, unix.EINTR) {
			return fmt.Errorf("uvc: epoll wait: %w", waitErr)
		}
		for _, ev := range events[:max(n, 0)] {
			switch {
			case ev.Fd == int32(d.wake):
				var buf [8]byte
				_, _ = unix.Read(d.wake, buf[:])
			case ev.Events&unix.EPOLLHUP != 0:
				return ErrNodeRemoved
			}
		}
		if err := d.drainEvents(); err != nil {
			return err
		}
		d.reclaim()
		d.feed()
	}
	return ctx.Err()
}

func (d *Device) drainEvents() error {
	for {
		more, err := d.handleEvent()
		if err != nil || !more {
			return err
		}
	}
}

func (d *Device) isStreaming() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.streaming
}

func (d *Device) handleEvent() (bool, error) {
	var ev [sizeEvent]byte
	if err := ioctl(d.fd, vidiocDQEvent, unsafe.Pointer(&ev[0])); err != nil {
		switch {
		case errors.Is(err, unix.ENOENT):
			return false, nil
		case errors.Is(err, unix.ENODEV):
			return false, ErrNodeRemoved
		}
		return false, fmt.Errorf("uvc: dequeue event: %w", err)
	}
	return true, d.dispatch(ev)
}

func (d *Device) dispatch(ev [sizeEvent]byte) error {
	typ := binary.LittleEndian.Uint32(ev[0:])
	payload := ev[8:72]
	switch typ {
	case eventSetup:
		r := d.ctl.handleSetup(parseSetup(payload), d.cfg.ControlIntf, d.cfg.StreamingIntf)
		return d.respond(r)
	case eventData:
		length := int(int32(binary.LittleEndian.Uint32(payload[0:])))
		if length < 0 || length > 60 {
			length = 0
		}
		d.ctl.handleData(payload[4 : 4+length])
	case eventStreamOn:
		if err := d.startStreaming(); err != nil {
			d.stopStreaming()
			logger.Warn().Err(err).Msg("USB camera stream did not start")
		}
	case eventStreamOff, eventDisconnect:
		d.stopStreaming()
	}
	return nil
}

func (d *Device) respond(r response) error {
	var resp [sizeResponse]byte
	if r.stall {
		stallCode := -int32(unix.EL2HLT)
		binary.LittleEndian.PutUint32(resp[0:], uint32(stallCode))
	} else {
		binary.LittleEndian.PutUint32(resp[0:], uint32(len(r.data)))
		copy(resp[4:], r.data)
	}
	if err := ioctl(d.fd, uvciocSendResponse, unsafe.Pointer(&resp[0])); err != nil {
		return fmt.Errorf("uvc: send response: %w", err)
	}
	return nil
}

func (d *Device) startStreaming() error {
	d.stopStreaming()
	stream := d.ctl.stream()

	var f [sizeFormat]byte
	binary.LittleEndian.PutUint32(f[0:], bufTypeVideoOutput)
	binary.LittleEndian.PutUint32(f[4:], uint32(stream.Width))
	binary.LittleEndian.PutUint32(f[8:], uint32(stream.Height))
	binary.LittleEndian.PutUint32(f[12:], pixFmtMJPEG)
	binary.LittleEndian.PutUint32(f[16:], fieldNone)
	binary.LittleEndian.PutUint32(f[24:], uint32(stream.MaxSize))
	if err := ioctl(d.fd, vidiocSFmt, unsafe.Pointer(&f[0])); err != nil {
		return fmt.Errorf("uvc: set format: %w", err)
	}

	var req [sizeReqBufs]byte
	binary.LittleEndian.PutUint32(req[0:], uint32(d.cfg.Buffers))
	binary.LittleEndian.PutUint32(req[4:], bufTypeVideoOutput)
	binary.LittleEndian.PutUint32(req[8:], memoryMMAP)
	if err := ioctl(d.fd, vidiocReqBufs, unsafe.Pointer(&req[0])); err != nil {
		return fmt.Errorf("uvc: request buffers: %w", err)
	}
	count := int(binary.LittleEndian.Uint32(req[0:]))
	for i := 0; i < count; i++ {
		b := d.bufferStruct(i)
		if err := ioctl(d.fd, vidiocQueryBuf, unsafe.Pointer(&b[0])); err != nil {
			return fmt.Errorf("uvc: query buffer: %w", err)
		}
		offset := int64(binary.LittleEndian.Uint32(b[52:]))
		length := int(binary.LittleEndian.Uint32(b[56:]))
		mem, err := unix.Mmap(d.fd, offset, length, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
		if err != nil {
			return fmt.Errorf("uvc: map buffer: %w", err)
		}
		d.buffers = append(d.buffers, mem)
		d.free = append(d.free, i)
	}

	var placeholder []byte
	if d.cfg.Placeholder != nil {
		placeholder = d.cfg.Placeholder(stream.Width, stream.Height)
	}
	d.slot.reset(placeholder)
	d.queueFrame(false)

	typ := int32(bufTypeVideoOutput)
	if err := ioctl(d.fd, vidiocStreamOn, unsafe.Pointer(&typ)); err != nil {
		return fmt.Errorf("uvc: stream on: %w", err)
	}

	d.mu.Lock()
	d.streaming, d.stream = true, stream
	d.mu.Unlock()
	if d.cfg.OnStream != nil {
		d.cfg.OnStream(stream, true)
	}
	return nil
}

func (d *Device) stopStreaming() {
	d.mu.Lock()
	was, stream := d.streaming, d.stream
	d.streaming = false
	d.mu.Unlock()

	if len(d.buffers) > 0 {
		typ := int32(bufTypeVideoOutput)
		_ = ioctl(d.fd, vidiocStreamOff, unsafe.Pointer(&typ))
		for _, b := range d.buffers {
			_ = unix.Munmap(b)
		}
		var req [sizeReqBufs]byte
		binary.LittleEndian.PutUint32(req[4:], bufTypeVideoOutput)
		binary.LittleEndian.PutUint32(req[8:], memoryMMAP)
		_ = ioctl(d.fd, vidiocReqBufs, unsafe.Pointer(&req[0]))
	}
	d.buffers, d.free = nil, nil
	d.slot.reset(nil)
	if was && d.cfg.OnStream != nil {
		d.cfg.OnStream(stream, false)
	}
}

func (d *Device) bufferStruct(index int) [sizeBuffer]byte {
	var b [sizeBuffer]byte
	binary.LittleEndian.PutUint32(b[0:], uint32(index))
	binary.LittleEndian.PutUint32(b[4:], bufTypeVideoOutput)
	binary.LittleEndian.PutUint32(b[48:], memoryMMAP)
	return b
}

func (d *Device) reclaim() {
	for len(d.free) < len(d.buffers) {
		b := d.bufferStruct(0)
		if err := ioctl(d.fd, vidiocDQBuf, unsafe.Pointer(&b[0])); err != nil {
			return
		}
		d.free = append(d.free, int(binary.LittleEndian.Uint32(b[0:])))
	}
}

func (d *Device) feed() {
	if !d.isStreaming() || len(d.free) == 0 {
		return
	}
	d.queueFrame(time.Since(d.lastQueued) >= keepAliveInterval)
}

func (d *Device) queueFrame(repeat bool) {
	if len(d.free) == 0 {
		return
	}
	index := d.free[len(d.free)-1]
	n, fresh := d.slot.copyTo(d.buffers[index], repeat)
	if n == 0 {
		return
	}
	b := d.bufferStruct(index)
	binary.LittleEndian.PutUint32(b[8:], uint32(n))
	binary.LittleEndian.PutUint32(b[16:], fieldNone)
	if err := ioctl(d.fd, vidiocQBuf, unsafe.Pointer(&b[0])); err != nil {
		return
	}
	d.free = d.free[:len(d.free)-1]
	d.lastQueued = time.Now()
	d.slot.count(true, !fresh)
}

func ioctl(fd int, req uintptr, arg unsafe.Pointer) error {
	for {
		_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), req, uintptr(arg))
		if errno == unix.EINTR {
			continue
		}
		if errno != 0 {
			return errno
		}
		return nil
	}
}
