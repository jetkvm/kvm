package audio

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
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

	MinGainDB = -24.0
	MaxGainDB = 24.0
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

// Capture is an audio capture stream that yields 20 ms encoded frames.
type Capture interface {
	ReadEncoded(Codec) ([]byte, error)
	Close() error
}

// pcmEncoder encodes 48 kHz stereo S16_LE 20 ms frames into PCMU or G.722.
type pcmEncoder struct {
	pcm16       []int16
	pcmu        []byte
	g722        []byte
	mono16k     []int16
	g722Encoder *G722Encoder
}

func newPCMEncoder() pcmEncoder {
	return pcmEncoder{
		pcm16:       make([]int16, CaptureFrameSize*CaptureChannels),
		pcmu:        make([]byte, PCMUFrameSize),
		g722:        make([]byte, G722EncodedFrameSize),
		mono16k:     make([]int16, G722InputFrameSize),
		g722Encoder: NewG722Encoder(),
	}
}

func (e *pcmEncoder) encode(codec Codec) ([]byte, error) {
	switch codec {
	case CodecG722:
		return e.encodeG722(), nil
	case CodecPCMU:
		return e.encodePCMU(), nil
	default:
		return nil, fmt.Errorf("unsupported audio codec: %s", codec)
	}
}

// encodePCMU downsamples 48 kHz stereo to 8 kHz mono (6 stereo pairs → 1
// sample) and mu-law encodes each. Sum across all source samples before the
// single divide keeps every LSB of precision.
func (e *pcmEncoder) encodePCMU() []byte {
	const pairsPerSample = 6
	for i := 0; i < PCMUFrameSize; i++ {
		base := i * pairsPerSample * CaptureChannels
		var sum int32
		for j := 0; j < pairsPerSample*CaptureChannels; j++ {
			sum += int32(e.pcm16[base+j])
		}
		e.pcmu[i] = LinearToPCMU(int16(sum / (pairsPerSample * CaptureChannels)))
	}
	return e.pcmu
}

// encodeG722 downsamples 48 kHz stereo to 16 kHz mono (3 stereo pairs → 1
// sample) then runs the G.722 encoder.
func (e *pcmEncoder) encodeG722() []byte {
	const pairsPerSample = 3
	for i := 0; i < G722InputFrameSize; i++ {
		base := i * pairsPerSample * CaptureChannels
		var sum int32
		for j := 0; j < pairsPerSample*CaptureChannels; j++ {
			sum += int32(e.pcm16[base+j])
		}
		e.mono16k[i] = int16(sum / (pairsPerSample * CaptureChannels))
	}

	n := e.g722Encoder.Encode(e.g722, e.mono16k)
	return e.g722[:n]
}

// ClampGainDB clamps a software gain value in dB to [MinGainDB, MaxGainDB].
func ClampGainDB(gainDB float64) float64 {
	if math.IsNaN(gainDB) || math.IsInf(gainDB, 0) {
		return 0
	}
	if gainDB < MinGainDB {
		return MinGainDB
	}
	if gainDB > MaxGainDB {
		return MaxGainDB
	}
	return gainDB
}

// ApplyGainDB scales PCM S16_LE samples in-place by gainDB with int16 saturation.
// A gainDB of 0 is a no-op.
func ApplyGainDB(pcm []int16, gainDB float64) {
	gainDB = ClampGainDB(gainDB)
	if gainDB == 0 {
		return
	}
	scale := math.Pow(10, gainDB/20.0)
	for i, s := range pcm {
		scaled := math.Round(float64(s) * scale)
		if scaled > math.MaxInt16 {
			pcm[i] = math.MaxInt16
		} else if scaled < math.MinInt16 {
			pcm[i] = math.MinInt16
		} else {
			pcm[i] = int16(scaled)
		}
	}
}

// FindALSACard searches sysSoundDir (typically "/sys/class/sound") for a card*
// entry whose "id" file matches cardID, returning its card index.
func FindALSACard(sysSoundDir, cardID string) (int, bool) {
	entries, err := os.ReadDir(sysSoundDir)
	if err != nil {
		return 0, false
	}

	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, "card") {
			continue
		}
		id, err := os.ReadFile(filepath.Join(sysSoundDir, name, "id"))
		if err != nil || strings.TrimSpace(string(id)) != cardID {
			continue
		}
		if card, err := strconv.Atoi(strings.TrimPrefix(name, "card")); err == nil && card >= 0 {
			return card, true
		}
	}
	return 0, false
}

// ResolveALSACaptureDevice resolves "/dev/snd/pcmC<N>D0c" for cardID under
// sysSoundDir, falling back to fallbackDevice if not found.
func ResolveALSACaptureDevice(sysSoundDir, cardID, fallbackDevice string) string {
	if card, ok := FindALSACard(sysSoundDir, cardID); ok {
		return fmt.Sprintf("/dev/snd/pcmC%dD0c", card)
	}
	return fallbackDevice
}
