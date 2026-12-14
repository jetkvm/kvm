package kvm

import (
	"os"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	hdmiReceiverDevice = "/dev/v4l-subdev2"
	hdmiSourcePoll     = 500 * time.Millisecond

	// VIDIOC_G_CTRL of linux/videodev2.h and V4L2_CID_DV_RX_POWER_PRESENT of
	// linux/v4l2-controls.h.
	vidiocGCtrl             = 0xc008561b
	v4l2CIDDVRXPowerPresent = 0x00a00964
)

// hdmiSource reads whether the target's HDMI output supplies +5 V to the
// KVM's HDMI input. A read that fails counts as a source.
type hdmiSource struct {
	receiver *os.File
	readAt   time.Time
	present  bool
	failed   bool
}

func (h *hdmiSource) read() bool {
	now := time.Now()
	if !h.readAt.IsZero() && now.Sub(h.readAt) < hdmiSourcePoll {
		return h.present
	}
	h.readAt = now
	present, err := h.powerPresent()
	if err != nil {
		if !h.failed {
			osServicesLogger.Warn().Err(err).Msg("cannot read the HDMI source's +5 V")
		}
		present = true
	}
	h.failed = err != nil
	h.present = present
	return present
}

func (h *hdmiSource) powerPresent() (bool, error) {
	if h.receiver == nil {
		receiver, err := os.OpenFile(hdmiReceiverDevice, os.O_RDWR, 0)
		if err != nil {
			return false, err
		}
		h.receiver = receiver
	}
	control := struct {
		id    uint32
		value int32
	}{id: v4l2CIDDVRXPowerPresent}
	// The receiver driver returns the value as the ioctl's result too, so a
	// result above 0 is no error.
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, h.receiver.Fd(), vidiocGCtrl, uintptr(unsafe.Pointer(&control)))
	if errno != 0 {
		return false, errno
	}
	return control.value != 0, nil
}
