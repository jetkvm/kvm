// Package capture records short clips from the device's own video pipeline,
// without a WebRTC loopback. (Screenshots are served by the native snapshot
// path; see screenshot.go in the main package.) Everything here is bounded
// (duration, bytes, concurrency) because the device has very little CPU,
// memory and flash to spare and these endpoints are reachable over the network.
package capture

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"time"

	"github.com/jetkvm/kvm/internal/framehub"
)

// Hard limits. Configuration can lower the defaults but never exceed these.
const (
	// HardMaxDuration is the absolute ceiling for a recording.
	HardMaxDuration = 120 * time.Second
	// DefaultMaxDuration is used when nothing is configured. It is long enough
	// to capture a host rebooting through POST, UEFI and the boot loader.
	DefaultMaxDuration = 60 * time.Second
	// MaxBytes caps the size of a single recording.
	MaxBytes = 64 << 20
	// subscriberBuffer is ~1-2 s of frames; a slower consumer drops frames.
	subscriberBuffer = 120
)

// keyframeTimeout bounds the wait for a first keyframe.
var keyframeTimeout = 10 * time.Second

var (
	ErrBusy              = errors.New("another capture is already in progress")
	ErrDurationTooLong   = errors.New("requested duration exceeds the configured maximum")
	ErrInterrupted       = errors.New("the video was stopped by another request")
	ErrSizeLimit         = errors.New("recording reached the size limit")
	ErrFramesDropped     = errors.New("frames were lost because the reader was too slow")
	ErrInvalidDuration   = errors.New("duration must be positive")
	ErrUnsupportedCodec  = errors.New("capture only supports H.264; the active stream is H.265")
	ErrNoKeyframe        = errors.New("no video keyframe received (is a host connected and sending video?)")
	ErrSourceUnavailable = errors.New("video source unavailable")
)

// Codec of the frames currently flowing through the hub.
type Codec string

const (
	CodecH264 Codec = "h264"
	CodecH265 Codec = "h265"
)

// Source makes sure the video pipeline is producing frames for the duration
// of a capture and reports the codec it is producing.
type Source interface {
	// Acquire starts the pipeline if needed. release must be called exactly
	// once; it stops the pipeline again only if Acquire was what started it.
	Acquire(ctx context.Context) (codec Codec, release func(), err error)
}

// Manager serializes recordings and enforces limits.
type Manager struct {
	Hub    *framehub.Hub
	Source Source
	// MaxDuration returns the configured recording ceiling. It is clamped to
	// HardMaxDuration; nil or non-positive means DefaultMaxDuration.
	MaxDuration func() time.Duration
	// MaxBytes caps one recording; zero means the package MaxBytes.
	MaxBytes int64
	// Interruptions, if set, returns a counter that increases whenever something
	// else deliberately stops the video. A recording that sees it change while it
	// held the slot returns ErrInterrupted. It is sampled inside the slot, so
	// another request's interruption cannot be blamed on this recording.
	Interruptions func() uint64

	sem chan struct{}
}

// NewManager returns a Manager with its concurrency limit of one in place.
func NewManager(hub *framehub.Hub, src Source, maxDuration func() time.Duration) *Manager {
	return &Manager{Hub: hub, Source: src, MaxDuration: maxDuration, sem: make(chan struct{}, 1)}
}

// EffectiveMaxDuration is the limit actually enforced right now.
func (m *Manager) EffectiveMaxDuration() time.Duration {
	d := DefaultMaxDuration
	if m.MaxDuration != nil {
		if v := m.MaxDuration(); v > 0 {
			d = v
		}
	}
	if d > HardMaxDuration {
		d = HardMaxDuration
	}
	return d
}

func (m *Manager) begin(ctx context.Context) (codec Codec, done func(), err error) {
	select {
	case m.sem <- struct{}{}:
	default:
		return "", nil, ErrBusy
	}
	codec, release, err := m.Source.Acquire(ctx)
	if err != nil {
		<-m.sem
		return "", nil, fmt.Errorf("%w: %v", ErrSourceUnavailable, err)
	}
	if codec != CodecH264 {
		release()
		<-m.sem
		return "", nil, ErrUnsupportedCodec
	}
	return codec, func() { release(); <-m.sem }, nil
}

// Record writes an Annex-B H.264 elementary stream, starting at a keyframe,
// to w for the requested duration. It returns the bytes written.
//
// The duration must not exceed EffectiveMaxDuration; it is rejected rather
// than silently truncated so callers can't mistake a short clip for a full one.
// Output is also capped at MaxBytes.
func (m *Manager) Record(ctx context.Context, w io.Writer, d time.Duration) (written int64, err error) {
	if d <= 0 {
		return 0, ErrInvalidDuration
	}
	if max := m.EffectiveMaxDuration(); d > max {
		return 0, fmt.Errorf("%w (%s > %s)", ErrDurationTooLong, d, max)
	}
	_, done, err := m.begin(ctx)
	if err != nil {
		return 0, err
	}
	defer done()
	// Registered after done, so it runs before the slot is released.
	if m.Interruptions != nil {
		before := m.Interruptions()
		defer func() {
			if err == nil && m.Interruptions() != before {
				err = ErrInterrupted
			}
		}()
	}

	sub := m.Hub.Subscribe(subscriberBuffer)
	defer sub.Close()
	// The hub never blocks, so a reader that cannot keep up loses frames and the
	// clip would no longer decode cleanly. Count every loss since subscribing:
	// the reader drains the hub while it waits for a keyframe, so nothing is
	// lost then, and a baseline taken when the keyframe is read would miss
	// frames dropped while it sat in the queue.
	defer func() {
		if err == nil && sub.Dropped() > 0 {
			err = ErrFramesDropped
		}
	}()

	// The duration clock starts at the first keyframe; waiting for one is
	// bounded separately so a stalled source can't hold the slot forever.
	startCtx, cancelStart := context.WithTimeout(ctx, keyframeTimeout)
	defer cancelStart()

	var (
		ps      paramSets
		started bool
		end     <-chan time.Time
	)
	for {
		var timeout <-chan struct{}
		if !started {
			timeout = startCtx.Done()
		}
		select {
		case <-ctx.Done():
			return written, ctx.Err()
		case <-timeout:
			return written, ErrNoKeyframe
		case <-end:
			return written, nil
		case f, ok := <-sub.C:
			if !ok {
				return written, nil
			}
			units := splitNALUnits(f.Data)
			hasIDR := ps.observe(units)
			var out []byte
			if !started {
				if !hasIDR || !ps.ready() {
					continue
				}
				started = true
				t := time.NewTimer(d)
				defer t.Stop()
				end = t.C
				// Lead with the remembered parameter sets in case they came
				// in an earlier frame than this IDR.
				out = annexB(append([][]byte{ps.sps, ps.pps}, nonParamUnits(units)...)...)
			} else {
				out = f.Data
			}
			if written+int64(len(out)) > m.maxBytes() {
				return written, ErrSizeLimit
			}
			n, err := w.Write(out)
			written += int64(n)
			if err != nil {
				return written, err
			}
		}
	}
}

func (m *Manager) maxBytes() int64 {
	if m.MaxBytes > 0 && m.MaxBytes < MaxBytes {
		return m.MaxBytes
	}
	return MaxBytes
}

func nonParamUnits(units [][]byte) [][]byte {
	var out [][]byte
	for _, u := range units {
		if t := nalType(u); t != nalSPS && t != nalPPS {
			out = append(out, u)
		}
	}
	return out
}

// ParseDuration parses a request's duration in (fractional) seconds and
// rejects anything non-positive, non-finite or above max, before converting to
// a time.Duration so absurd values cannot overflow.
func ParseDuration(v string, max time.Duration) (time.Duration, error) {
	secs, err := strconv.ParseFloat(v, 64)
	if err != nil || math.IsNaN(secs) || secs <= 0 {
		return 0, fmt.Errorf("%w: %q", ErrInvalidDuration, v)
	}
	if secs > max.Seconds() {
		return 0, fmt.Errorf("%w (%gs > %s)", ErrDurationTooLong, secs, max)
	}
	return time.Duration(secs * float64(time.Second)), nil
}
