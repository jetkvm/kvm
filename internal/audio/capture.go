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

// captureEncoder turns 20 ms frames of 48 kHz interleaved stereo capture audio
// into PCMU (8 kHz) or G.722 (16 kHz) payloads. Its buffers are reused, so a
// returned payload is only valid until the next call.
type captureEncoder struct {
	pcmu        []byte
	g722        []byte
	mono        []int16
	to8k        *decimator
	to16k       *decimator
	g722Encoder *G722Encoder
}

func newCaptureEncoder() *captureEncoder {
	return &captureEncoder{
		pcmu:        make([]byte, PCMUFrameSize),
		g722:        make([]byte, G722EncodedFrameSize),
		mono:        make([]int16, G722InputFrameSize),
		to8k:        newDecimator(CaptureSampleRate/8000, pcmuDecimateTaps, pcmuDecimateCutoff, pcmuDecimateBeta),
		to16k:       newDecimator(CaptureSampleRate/G722InputSampleRate, g722DecimateTaps, g722DecimateCutoff, g722DecimateBeta),
		g722Encoder: NewG722Encoder(),
	}
}

// encodePCMU resamples pcm to 8 kHz mono and mu-law encodes each sample.
func (e *captureEncoder) encodePCMU(pcm []int16) []byte {
	mono := e.to8k.decimate(e.mono, pcm)
	for i, s := range mono {
		e.pcmu[i] = LinearToPCMU(s)
	}
	return e.pcmu[:len(mono)]
}

// encodeG722 resamples pcm to 16 kHz mono and runs the G.722 encoder.
func (e *captureEncoder) encodeG722(pcm []int16) []byte {
	n := e.g722Encoder.Encode(e.g722, e.to16k.decimate(e.mono, pcm))
	return e.g722[:n]
}

// ErrNoAudioData is returned when the capture device produced no frames this
// poll cycle. The caller should retry; it is not a fatal error.
var ErrNoAudioData = errors.New("audio capture idle")
