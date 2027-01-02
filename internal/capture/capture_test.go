package capture

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jetkvm/kvm/internal/framehub"
)

type fakeSource struct {
	codec    Codec
	err      error
	acquired atomic.Int32
	released atomic.Int32
}

func (f *fakeSource) Acquire(context.Context) (Codec, func(), error) {
	if f.err != nil {
		return "", nil, f.err
	}
	f.acquired.Add(1)
	return f.codec, func() { f.released.Add(1) }, nil
}

var (
	sps  = []byte{0x67, 1, 2}
	pps  = []byte{0x68, 3}
	idr  = []byte{0x65, 9, 9}
	pFrm = []byte{0x41, 7}
	sc4  = []byte{0, 0, 0, 1}
	sc3  = []byte{0, 0, 1}
)

func frame(sc []byte, units ...[]byte) []byte {
	var b []byte
	for _, u := range units {
		b = append(b, sc...)
		b = append(b, u...)
	}
	return b
}

func newMgr(src Source, max time.Duration) (*Manager, *framehub.Hub) {
	h := &framehub.Hub{}
	return NewManager(h, src, func() time.Duration { return max }), h
}

// publishUntil keeps publishing frames until stop is closed.
func publishLoop(h *framehub.Hub, stop <-chan struct{}, frames ...[]byte) {
	go func() {
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			h.Publish(frames[i%len(frames)], 0)
			time.Sleep(time.Millisecond)
		}
	}()
}

func TestSplitNALUnitsMixedStartCodes(t *testing.T) {
	data := append(frame(sc4, sps, pps), frame(sc3, idr)...)
	u := splitNALUnits(data)
	if len(u) != 3 || !bytes.Equal(u[0], sps) || !bytes.Equal(u[1], pps) || !bytes.Equal(u[2], idr) {
		t.Fatalf("units = %x", u)
	}
}

func TestRecordRejectsOverLongAndInvalidDuration(t *testing.T) {
	src := &fakeSource{codec: CodecH264}
	m, _ := newMgr(src, 5*time.Second)
	var buf bytes.Buffer
	if _, err := m.Record(context.Background(), &buf, 6*time.Second); !errors.Is(err, ErrDurationTooLong) {
		t.Fatalf("err = %v", err)
	}
	if _, err := m.Record(context.Background(), &buf, 0); !errors.Is(err, ErrInvalidDuration) {
		t.Fatalf("err = %v", err)
	}
	if _, err := m.Record(context.Background(), &buf, -time.Second); !errors.Is(err, ErrInvalidDuration) {
		t.Fatalf("err = %v", err)
	}
	if src.acquired.Load() != 0 {
		t.Fatal("pipeline must not start for a rejected request")
	}
}

func TestEffectiveMaxDurationClampedToHardCeiling(t *testing.T) {
	m, _ := newMgr(&fakeSource{}, time.Hour)
	if got := m.EffectiveMaxDuration(); got != HardMaxDuration {
		t.Fatalf("got %s", got)
	}
	m, _ = newMgr(&fakeSource{}, 0)
	if got := m.EffectiveMaxDuration(); got != DefaultMaxDuration {
		t.Fatalf("got %s", got)
	}
	m.MaxDuration = nil
	if got := m.EffectiveMaxDuration(); got != DefaultMaxDuration {
		t.Fatalf("got %s", got)
	}
}

func TestRecordStopsAtDurationAndStartsAtKeyframe(t *testing.T) {
	src := &fakeSource{codec: CodecH264}
	m, h := newMgr(src, time.Second)
	stop := make(chan struct{})
	defer close(stop)
	publishLoop(h, stop, frame(sc4, pFrm), frame(sc4, sps, pps, idr), frame(sc4, pFrm))

	var buf bytes.Buffer
	start := time.Now()
	n, err := m.Record(context.Background(), &buf, 100*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if el := time.Since(start); el > time.Second {
		t.Fatalf("took %s", el)
	}
	if n == 0 || int64(buf.Len()) != n {
		t.Fatalf("n=%d len=%d", n, buf.Len())
	}
	if !bytes.HasPrefix(buf.Bytes(), frame(sc4, sps, pps, idr)) {
		t.Fatalf("clip must start with SPS/PPS/IDR, got %x", buf.Bytes()[:12])
	}
}

func TestRecordHonoursContextCancel(t *testing.T) {
	m, h := newMgr(&fakeSource{codec: CodecH264}, time.Second)
	stop := make(chan struct{})
	defer close(stop)
	publishLoop(h, stop, frame(sc4, sps, pps, idr))
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(50 * time.Millisecond); cancel() }()
	var buf bytes.Buffer
	if _, err := m.Record(ctx, &buf, time.Second); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
}

func setKeyframeTimeout(d time.Duration) (restore func()) {
	old := keyframeTimeout
	keyframeTimeout = d
	return func() { keyframeTimeout = old }
}

func TestParseDuration(t *testing.T) {
	max := 5 * time.Second
	for _, v := range []string{"", "abc", "NaN", "-3", "0", "-Inf"} {
		if _, err := ParseDuration(v, max); !errors.Is(err, ErrInvalidDuration) {
			t.Errorf("%q: err = %v, want invalid", v, err)
		}
	}
	for _, v := range []string{"5.01", "6", "1e300", "+Inf", "100000000"} {
		if _, err := ParseDuration(v, max); !errors.Is(err, ErrDurationTooLong) {
			t.Errorf("%q: err = %v, want too long", v, err)
		}
	}
	for v, want := range map[string]time.Duration{"1": time.Second, "0.5": 500 * time.Millisecond, "5": 5 * time.Second} {
		if got, err := ParseDuration(v, max); err != nil || got != want {
			t.Errorf("%q: got %v, %v", v, got, err)
		}
	}
}

func record(m *Manager) error {
	_, err := m.Record(context.Background(), &bytes.Buffer{}, 100*time.Millisecond)
	return err
}

func TestParamSetsFromEarlierFramePrefixClip(t *testing.T) {
	m, h := newMgr(&fakeSource{codec: CodecH264}, time.Second)
	stop := make(chan struct{})
	defer close(stop)
	// SPS/PPS arrive separately from the IDR slice.
	publishLoop(h, stop, frame(sc4, sps, pps), frame(sc4, pFrm), frame(sc4, idr))
	var buf bytes.Buffer
	if _, err := m.Record(context.Background(), &buf, 100*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(buf.Bytes(), frame(sc4, sps, pps, idr)) {
		t.Fatalf("clip must start with SPS/PPS/IDR, got %x", buf.Bytes()[:12])
	}
}

func TestRejectsH265AndFreesSlot(t *testing.T) {
	src := &fakeSource{codec: CodecH265}
	m, _ := newMgr(src, time.Second)
	for i := 0; i < 2; i++ {
		if err := record(m); !errors.Is(err, ErrUnsupportedCodec) {
			t.Fatalf("err = %v", err)
		}
	}
	if src.acquired.Load() != src.released.Load() {
		t.Fatal("source leaked")
	}
}

func TestConcurrentRecordingIsRejected(t *testing.T) {
	src := &fakeSource{codec: CodecH264}
	m, h := newMgr(src, time.Second)
	stop := make(chan struct{})
	defer close(stop)
	publishLoop(h, stop, frame(sc4, sps, pps, idr))

	done := make(chan error, 1)
	go func() {
		_, err := m.Record(context.Background(), &bytes.Buffer{}, 300*time.Millisecond)
		done <- err
	}()
	deadline := time.Now().Add(time.Second)
	for src.acquired.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if err := record(m); !errors.Is(err, ErrBusy) {
		t.Fatalf("err = %v, want ErrBusy", err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestNoKeyframeTimesOut(t *testing.T) {
	defer setKeyframeTimeout(50 * time.Millisecond)()
	m, _ := newMgr(&fakeSource{codec: CodecH264}, time.Second)
	if err := record(m); !errors.Is(err, ErrNoKeyframe) {
		t.Fatalf("err = %v", err)
	}
}

func TestSourceErrorFreesSlot(t *testing.T) {
	m, _ := newMgr(&fakeSource{err: errors.New("boom")}, time.Second)
	for i := 0; i < 2; i++ {
		if err := record(m); !errors.Is(err, ErrSourceUnavailable) {
			t.Fatalf("err = %v", err)
		}
	}
}

func TestRecordStopsAtSizeLimitWithError(t *testing.T) {
	m, h := newMgr(&fakeSource{codec: CodecH264}, time.Second)
	m.MaxBytes = 20
	stop := make(chan struct{})
	defer close(stop)
	publishLoop(h, stop, frame(sc4, sps, pps, idr))
	var buf bytes.Buffer
	n, err := m.Record(context.Background(), &buf, time.Second)
	if !errors.Is(err, ErrSizeLimit) {
		t.Fatalf("err = %v, want ErrSizeLimit", err)
	}
	if n > 20 || int64(buf.Len()) != n {
		t.Fatalf("wrote %d (buf %d), cap is 20", n, buf.Len())
	}
}

func TestRecordReportsInterruptionOnlyFromItsOwnWindow(t *testing.T) {
	var n atomic.Uint64
	m, h := newMgr(&fakeSource{codec: CodecH264}, time.Second)
	m.Interruptions = n.Load
	stop := make(chan struct{})
	defer close(stop)
	publishLoop(h, stop, frame(sc4, sps, pps, idr))

	// Bumped before the recording takes the slot: not this recording's problem.
	n.Add(1)
	if _, err := m.Record(context.Background(), &bytes.Buffer{}, 50*time.Millisecond); err != nil {
		t.Fatalf("earlier interruption blamed on a later recording: %v", err)
	}
	// Bumped while it records: from its first write, which is after it sampled
	// the counter, so the order does not depend on timing.
	once := sync.Once{}
	w := writerFunc(func(p []byte) (int, error) {
		once.Do(func() { n.Add(1) })
		return len(p), nil
	})
	if _, err := m.Record(context.Background(), w, 100*time.Millisecond); !errors.Is(err, ErrInterrupted) {
		t.Fatalf("err = %v, want ErrInterrupted", err)
	}
}

func TestRecordReportsDroppedFrames(t *testing.T) {
	m, h := newMgr(&fakeSource{codec: CodecH264}, time.Second)
	stop := make(chan struct{})
	defer close(stop)
	publishLoop(h, stop, frame(sc4, sps, pps, idr))
	// The reader is inside this first write, so nothing drains the hub while a
	// full buffer's worth and one more frame are published: at least one is
	// dropped, whatever the timing.
	once := sync.Once{}
	w := writerFunc(func(p []byte) (int, error) {
		once.Do(func() {
			for i := 0; i <= subscriberBuffer; i++ {
				h.Publish(frame(sc4, sps, pps, idr), 0)
			}
		})
		return len(p), nil
	})
	if _, err := m.Record(context.Background(), w, 50*time.Millisecond); !errors.Is(err, ErrFramesDropped) {
		t.Fatalf("err = %v, want ErrFramesDropped", err)
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }
