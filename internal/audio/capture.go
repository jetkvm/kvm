package audio

import (
	"errors"
	"time"
)

const (
	frameMilliseconds    = 20
	FrameDuration        = frameMilliseconds * time.Millisecond
	CaptureSampleRate    = 48000
	CaptureChannels      = 2
	CaptureFrameSize     = CaptureSampleRate * frameMilliseconds / 1000
	captureBufferFrames  = CaptureSampleRate * 80 / 1000
	PCMUFrameSize        = 8000 * frameMilliseconds / 1000
	G722InputSampleRate  = 16000
	G722InputFrameSize   = G722InputSampleRate * frameMilliseconds / 1000
	G722EncodedFrameSize = G722InputFrameSize / 2
)

type Codec int

const (
	CodecPCMU Codec = iota
	CodecG722
)

func (c Codec) String() string {
	switch c {
	case CodecG722:
		return "G722"
	case CodecPCMU:
		return "PCMU"
	default:
		return "unknown"
	}
}

// ErrNoAudioData is returned when the capture device produced no frames this
// poll cycle. The caller should retry; it is not a fatal error.
var ErrNoAudioData = errors.New("audio capture idle")
