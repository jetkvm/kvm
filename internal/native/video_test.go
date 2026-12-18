//go:build !linux || !arm || !cgo

package native

import (
	"bytes"
	"errors"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type bridgeCall struct {
	op  string // "quality" or "edid"
	arg any
	at  time.Time
}

// bridgeRecorder records each call that reaches the stubbed video bridge.
type bridgeRecorder struct {
	mu    sync.Mutex
	calls []bridgeCall
}

func (r *bridgeRecorder) record(op string, arg any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, bridgeCall{op: op, arg: arg, at: time.Now()})
}

func (r *bridgeRecorder) snapshot() []bridgeCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]bridgeCall(nil), r.calls...)
}

// newVideoTestNative returns a Native whose quality factor and EDID changes
// succeed and are recorded, with streaming reported as Active and the given
// settle window. The stubs are restored after every goroutine started with
// goChange has returned.
func newVideoTestNative(t *testing.T, window time.Duration) (*Native, *bridgeRecorder) {
	t.Helper()

	r := &bridgeRecorder{}
	prevQuality, prevStatus, prevEDID := videoSetStreamQualityFactorStub, videoGetStreamingStatusStub, videoSetEDIDStub
	prevTimeout := extraLockTimeout
	t.Cleanup(func() {
		videoSetStreamQualityFactorStub, videoGetStreamingStatusStub, videoSetEDIDStub = prevQuality, prevStatus, prevEDID
		extraLockTimeout = prevTimeout
	})

	videoSetStreamQualityFactorStub = func(factor float64) error {
		r.record("quality", factor)
		return nil
	}
	videoGetStreamingStatusStub = func() VideoStreamingStatus { return VideoStreamingStatusActive }
	videoSetEDIDStub = func(edid string) error {
		r.record("edid", edid)
		return nil
	}
	extraLockTimeout = window

	return NewNative(NativeOptions{}), r
}

// goChange runs change in a goroutine and returns its result channel. The test
// cleanup waits for the goroutine before the stubs are restored, also when the
// test fails early.
func goChange(t *testing.T, change func() error) <-chan error {
	t.Helper()

	errc := make(chan error, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		errc <- change()
	}()
	t.Cleanup(func() { <-done })
	return errc
}

// waitForWaitingChanges waits until want goroutines are parked on a mutex in
// a video setter, then checks that videoLock is free and extraLock is held, so
// they are parked on extraLock: waiting for the settle window without holding
// or queueing on videoLock.
func waitForWaitingChanges(t *testing.T, n *Native, want int) {
	t.Helper()

	buf := make([]byte, 1<<20)
	deadline := time.Now().Add(10 * time.Second)
	for {
		buf = buf[:runtime.Stack(buf[:cap(buf)], true)]
		got := 0
		for g := range bytes.SplitSeq(buf, []byte("\n\n")) {
			if bytes.Contains(g, []byte("[sync.Mutex.Lock")) && bytes.Contains(g, []byte("(*Native).VideoSet")) {
				got++
			}
		}
		if got == want {
			requireSettling(t, n, true)
			return
		}
		require.True(t, time.Now().Before(deadline), "%d of %d changes waiting", got, want)
		time.Sleep(time.Millisecond)
	}
}

// requireSettling reports whether a settle window is running: n.extraLock is
// held and n.videoLock is free.
func requireSettling(t *testing.T, n *Native, settling bool) {
	t.Helper()

	require.True(t, n.videoLock.TryLock(), "videoLock must be free")
	n.videoLock.Unlock()
	free := n.extraLock.TryLock()
	if free {
		n.extraLock.Unlock()
	}
	require.Equal(t, settling, !free, "settle window running")
}

// callGetters calls every video getter; they must not wait for a settle
// window or for a change waiting on one.
func callGetters(n *Native) {
	_, _ = n.VideoGetQualityFactor()
	_ = n.VideoGetStreamingStatus()
	_, _ = n.VideoGetEDID()
	_, _ = n.VideoLogStatus()
}

func TestVideoSetQualityFactorReturnsBeforeSettleWindow(t *testing.T) {
	n, calls := newVideoTestNative(t, 5*time.Second)

	require.NoError(t, n.VideoSetQualityFactor(0.5))
	require.Len(t, calls.snapshot(), 1)
	requireSettling(t, n, true)
}

func TestVideoGettersNotBlockedBySettleWindow(t *testing.T) {
	n, _ := newVideoTestNative(t, 5*time.Second)

	require.NoError(t, n.VideoSetQualityFactor(0.5))
	callGetters(n)
	requireSettling(t, n, true)
}

// A change inside the settle window of a previous change waits for the window
// to end without holding videoLock, succeeds, and opens its own window.
func TestVideoChangeWaitsOutSettleWindow(t *testing.T) {
	const window = time.Second
	cases := map[string]struct {
		change func(*Native) error
		call   bridgeCall
	}{
		"quality": {func(n *Native) error { return n.VideoSetQualityFactor(0.8) }, bridgeCall{op: "quality", arg: 0.8}},
		"edid":    {func(n *Native) error { return n.VideoSetEDID("") }, bridgeCall{op: "edid", arg: DefaultEDID}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			n, calls := newVideoTestNative(t, window)

			start := time.Now()
			require.NoError(t, n.VideoSetQualityFactor(0.5))
			changeDone := goChange(t, func() error { return tc.change(n) })
			waitForWaitingChanges(t, n, 1)

			callGetters(n)
			require.Len(t, calls.snapshot(), 1, "change must still be waiting")

			require.NoError(t, <-changeDone)
			got := calls.snapshot()
			require.Len(t, got, 2)
			require.Equal(t, tc.call.op, got[1].op)
			require.Equal(t, tc.call.arg, got[1].arg)
			// The window started after start, so this bound is exact.
			require.GreaterOrEqual(t, got[1].at.Sub(start), window)
			requireSettling(t, n, true)
		})
	}
}

func TestVideoChangeReleasesSettleLockWhenBridgeFails(t *testing.T) {
	cases := map[string]func(*testing.T, *Native){
		"quality error": func(t *testing.T, n *Native) {
			videoSetStreamQualityFactorStub = func(float64) error { return errors.New("bridge failed") }
			require.EqualError(t, n.VideoSetQualityFactor(0.5), "bridge failed")
		},
		"quality panic": func(t *testing.T, n *Native) {
			videoSetStreamQualityFactorStub = func(float64) error { panic("bridge failed") }
			require.PanicsWithValue(t, "bridge failed", func() { _ = n.VideoSetQualityFactor(0.5) })
		},
		"edid error": func(t *testing.T, n *Native) {
			videoSetEDIDStub = func(string) error { return errors.New("bridge failed") }
			require.EqualError(t, n.VideoSetEDID(""), "bridge failed")
		},
		"streaming status panic": func(t *testing.T, n *Native) {
			videoGetStreamingStatusStub = func() VideoStreamingStatus { panic("bridge failed") }
			require.PanicsWithValue(t, "bridge failed", func() { _ = n.VideoSetEDID("") })
		},
	}
	for name, fail := range cases {
		t.Run(name, func(t *testing.T) {
			n, calls := newVideoTestNative(t, 5*time.Second)
			quality, status, edid := videoSetStreamQualityFactorStub, videoGetStreamingStatusStub, videoSetEDIDStub

			fail(t, n)
			// A failed change releases both locks and opens no window.
			requireSettling(t, n, false)

			videoSetStreamQualityFactorStub, videoGetStreamingStatusStub, videoSetEDIDStub = quality, status, edid
			require.NoError(t, n.VideoSetEDID(DisabledEDID))
			require.NoError(t, n.VideoSetQualityFactor(0.8))
			got := calls.snapshot()
			require.Len(t, got, 2)
			require.Equal(t, "edid", got[0].op)
			require.Equal(t, "quality", got[1].op)
		})
	}
}

func TestVideoSetDisabledEDIDWaitsOutSettleWindow(t *testing.T) {
	const window = time.Second
	n, calls := newVideoTestNative(t, window)

	start := time.Now()
	require.NoError(t, n.VideoSetQualityFactor(0.5))

	// An active EDID change waits for the window first, then the disable.
	activeDone := goChange(t, func() error { return n.VideoSetEDID("") })
	waitForWaitingChanges(t, n, 1)
	disableDone := goChange(t, func() error { return n.VideoSetEDID(DisabledEDID) })
	waitForWaitingChanges(t, n, 2)
	require.NoError(t, <-activeDone)
	require.NoError(t, <-disableDone)

	got := calls.snapshot()
	require.Len(t, got, 3)
	require.Equal(t, DefaultEDID, got[1].arg, "disable must not jump ahead of the waiting change")
	require.Equal(t, "", got[2].arg)
	require.GreaterOrEqual(t, got[1].at.Sub(start), window)
	// The disable also waits out the window the active EDID change opened,
	// which started after its bridge call.
	require.GreaterOrEqual(t, got[2].at.Sub(got[1].at), window)

	// Disabling the EDID opens no window of its own.
	requireSettling(t, n, false)
}

// TestVideoSetQualityFactorLatency reports how long a quality factor change
// blocks its caller, and how long a getter called 50 ms into the settle window
// waits, with the production settle window. The bounds only check that
// neither waits for the window.
func TestVideoSetQualityFactorLatency(t *testing.T) {
	const window = 5 * time.Second
	n, _ := newVideoTestNative(t, window)

	idleStart := time.Now()
	_, _ = n.VideoGetQualityFactor()
	idle := time.Since(idleStart)

	var wg sync.WaitGroup
	t.Cleanup(wg.Wait)
	var getLatency time.Duration
	setStart := time.Now()
	wg.Go(func() {
		time.Sleep(time.Until(setStart.Add(50 * time.Millisecond)))
		getStart := time.Now()
		_, _ = n.VideoGetQualityFactor()
		getLatency = time.Since(getStart)
	})
	require.NoError(t, n.VideoSetQualityFactor(0.5))
	setLatency := time.Since(setStart)
	wg.Wait()

	t.Logf("VideoSetQualityFactor latency: %v", setLatency)
	t.Logf("VideoGetQualityFactor latency, 50ms into the settle window: %v", getLatency)
	t.Logf("idle VideoGetQualityFactor latency: %v", idle)
	require.Less(t, setLatency, window/2)
	require.Less(t, getLatency, window/2)
}
