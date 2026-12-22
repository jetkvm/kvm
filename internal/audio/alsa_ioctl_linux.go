//go:build linux

package audio

import (
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"
	"unsafe"
)

const (
	sndrvPCMAccessRWInterleaved = 3
	sndrvPCMFormatS16LE         = 2

	sndrvPCMHWParamAccess    = 0
	sndrvPCMHWParamFormat    = 1
	sndrvPCMHWParamFirstMask = 0
	sndrvPCMHWParamLastMask  = 2

	sndrvPCMHWParamChannels      = 10
	sndrvPCMHWParamRate          = 11
	sndrvPCMHWParamFirstInterval = 8
	sndrvPCMHWParamLastInterval  = 19

	sndrvIntervalInteger = 1 << 2

	directCaptureIdleWait = 100 * time.Millisecond
)

type sndMask struct {
	bits [8]uint32
}

func (m *sndMask) zero() {
	*m = sndMask{}
}

func (m *sndMask) setAll() {
	for i := range m.bits {
		m.bits[i] = ^uint32(0)
	}
}

func (m *sndMask) setBit(bit uint) {
	m.bits[bit>>5] |= 1 << (bit & 31)
}

type sndInterval struct {
	min   uint32
	max   uint32
	flags uint32
}

func (i *sndInterval) setExact(v uint32) {
	i.min = v
	i.max = v
	i.flags = sndrvIntervalInteger
}

type sndPCMHWParams struct {
	flags     uint32
	masks     [sndrvPCMHWParamLastMask - sndrvPCMHWParamFirstMask + 1]sndMask
	mres      [5]sndMask
	intervals [sndrvPCMHWParamLastInterval - sndrvPCMHWParamFirstInterval + 1]sndInterval
	ires      [9]sndInterval
	rmask     uint32
	cmask     uint32
	info      uint32
	msbits    uint32
	rateNum   uint32
	rateDen   uint32
	fifoSize  uint
	reserved  [64]byte
}

type sndXferi struct {
	result int
	buf    unsafe.Pointer
	frames uint
}

func ioc(dir, typ, nr, size uintptr) uintptr {
	return (dir << 30) | (size << 16) | (typ << 8) | nr
}

var (
	sndrvPCMIoctlHWParams    = ioc(3, 'A', 0x11, unsafe.Sizeof(sndPCMHWParams{}))
	sndrvPCMIoctlPrepare     = ioc(0, 'A', 0x40, 0)
	sndrvPCMIoctlReadiFrames = ioc(2, 'A', 0x51, unsafe.Sizeof(sndXferi{}))
)

// DirectALSACapture captures stereo S16_LE 20 ms frames (32 kHz–192 kHz)
// directly from a Linux ALSA PCM character device (/dev/snd/pcmC*D0c) using
// native ioctls, without CGO or libasound.
type DirectALSACapture struct {
	file         *os.File
	conn         syscall.RawConn
	enc          pcmEncoder
	sampleRate   uint32
	filledFrames int
	gainDB       float64
}

// OpenDirectALSACapture opens and configures an ALSA capture device via ioctl.
func OpenDirectALSACapture(device string, gainDB float64) (*DirectALSACapture, error) {
	fd, err := syscall.Open(device, syscall.O_RDONLY|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", device, err)
	}

	sampleRate, err := configureDirectPCM(uintptr(fd))
	if err != nil {
		syscall.Close(fd)
		return nil, err
	}

	file := os.NewFile(uintptr(fd), device)
	conn, err := file.SyscallConn()
	if err == nil {
		err = file.SetReadDeadline(time.Time{})
	}
	if err != nil {
		file.Close()
		return nil, fmt.Errorf("pcm descriptor is not pollable: %w", err)
	}

	return &DirectALSACapture{
		file:       file,
		conn:       conn,
		enc:        newPCMEncoderWithRate(sampleRate),
		sampleRate: sampleRate,
		gainDB:     ClampGainDB(gainDB),
	}, nil
}

// SampleRate returns the negotiated ALSA capture sample rate in Hz.
func (c *DirectALSACapture) SampleRate() uint32 {
	return c.sampleRate
}

func configureDirectPCM(fd uintptr) (uint32, error) {
	var lastErr error
	for _, rate := range SupportedCaptureRates {
		var params sndPCMHWParams
		for i := range params.masks {
			params.masks[i].setAll()
		}
		for i := range params.intervals {
			params.intervals[i].min = 0
			params.intervals[i].max = ^uint32(0)
		}
		params.rmask = ^uint32(0)

		accessIdx := sndrvPCMHWParamAccess - sndrvPCMHWParamFirstMask
		params.masks[accessIdx].zero()
		params.masks[accessIdx].setBit(sndrvPCMAccessRWInterleaved)

		formatIdx := sndrvPCMHWParamFormat - sndrvPCMHWParamFirstMask
		params.masks[formatIdx].zero()
		params.masks[formatIdx].setBit(sndrvPCMFormatS16LE)

		params.intervals[sndrvPCMHWParamChannels-sndrvPCMHWParamFirstInterval].setExact(CaptureChannels)
		params.intervals[sndrvPCMHWParamRate-sndrvPCMHWParamFirstInterval].setExact(rate)

		if err := ioctlPtr(fd, sndrvPCMIoctlHWParams, unsafe.Pointer(&params)); err != nil {
			lastErr = fmt.Errorf("SNDRV_PCM_IOCTL_HW_PARAMS (rate=%d): %w", rate, err)
			continue
		}
		if err := ioctlPtr(fd, sndrvPCMIoctlPrepare, nil); err != nil {
			return 0, fmt.Errorf("SNDRV_PCM_IOCTL_PREPARE: %w", err)
		}
		return rate, nil
	}
	return 0, lastErr
}

func ioctlPtr(fd uintptr, req uintptr, arg unsafe.Pointer) error {
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, req, uintptr(arg))
	if errno != 0 {
		return errno
	}
	return nil
}

// ReadEncoded reads one 20 ms frame (960 stereo samples) and encodes it.
func (c *DirectALSACapture) ReadEncoded(codec Codec) ([]byte, error) {
	if err := c.readPCM(); err != nil {
		return nil, err
	}
	ApplyGainDB(c.enc.pcm16, c.gainDB)
	return c.enc.encode(codec)
}

func (c *DirectALSACapture) readPCM() error {
	if c.file == nil {
		return syscall.EBADFD
	}
	if err := c.file.SetReadDeadline(time.Now().Add(directCaptureIdleWait)); err != nil {
		return err
	}

	var readErr error
	err := c.conn.Read(func(fd uintptr) bool {
		for c.filledFrames < c.enc.frameSize {
			remaining := c.enc.frameSize - c.filledFrames
			xfer := sndXferi{
				buf:    unsafe.Pointer(&c.enc.pcm16[c.filledFrames*CaptureChannels]),
				frames: uint(remaining),
			}
			err := ioctlPtr(fd, sndrvPCMIoctlReadiFrames, unsafe.Pointer(&xfer))
			if err != nil {
				if errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.EINTR) {
					return false
				}
				if errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.ESTRPIPE) {
					if prepErr := ioctlPtr(fd, sndrvPCMIoctlPrepare, nil); prepErr != nil {
						readErr = fmt.Errorf("SNDRV_PCM_IOCTL_PREPARE: %w", prepErr)
						return true
					}
					return false
				}
				readErr = fmt.Errorf("SNDRV_PCM_IOCTL_READI_FRAMES: %w", err)
				return true
			}
			if xfer.result <= 0 {
				return false
			}
			c.filledFrames += xfer.result
		}
		return true
	})

	if readErr != nil {
		c.filledFrames = 0
		return readErr
	}
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return ErrNoAudioData
	}
	if err != nil {
		c.filledFrames = 0
		return err
	}
	if c.filledFrames < c.enc.frameSize {
		return ErrNoAudioData
	}
	c.filledFrames = 0
	return nil
}

// Close closes the underlying ALSA PCM file descriptor.
func (c *DirectALSACapture) Close() error {
	if c.file != nil {
		err := c.file.Close()
		c.file = nil
		return err
	}
	return nil
}
