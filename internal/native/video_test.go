//go:build !linux || !arm || !cgo

package native

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// newSettleTestNative returns a Native whose quality factor change succeeds and
// signals entered each time the bridge is called. window sets the settle window.
func newSettleTestNative(t *testing.T, window time.Duration) (*Native, <-chan struct{}) {
	t.Helper()

	entered := make(chan struct{}, 16)
	prevStub := videoSetStreamQualityFactorStub
	prevTimeout := extraLockTimeout
	videoSetStreamQualityFactorStub = func(float64) error {
		entered <- struct{}{}
		return nil
	}
	extraLockTimeout = window
	t.Cleanup(func() {
		videoSetStreamQualityFactorStub = prevStub
		extraLockTimeout = prevTimeout
	})

	return NewNative(NativeOptions{}), entered
}

type edidCall struct {
	edid string
	at   time.Time
}

// edidRecorder records each call that reaches the videoSetEDID bridge.
type edidRecorder struct {
	mu    sync.Mutex
	calls []edidCall
}

func (r *edidRecorder) snapshot() []edidCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]edidCall(nil), r.calls...)
}

// stubActiveEDID reports streaming as Active and records EDID bridge calls.
func stubActiveEDID(t *testing.T) *edidRecorder {
	t.Helper()

	r := &edidRecorder{}
	prevStatus, prevSetEDID := videoGetStreamingStatusStub, videoSetEDIDStub
	videoGetStreamingStatusStub = func() VideoStreamingStatus { return VideoStreamingStatusActive }
	videoSetEDIDStub = func(edid string) error {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.calls = append(r.calls, edidCall{edid: edid, at: time.Now()})
		return nil
	}
	t.Cleanup(func() {
		videoGetStreamingStatusStub, videoSetEDIDStub = prevStatus, prevSetEDID
	})
	return r
}

func TestVideoSetQualityFactorReturnsBeforeSettleWindow(t *testing.T) {
	n, _ := newSettleTestNative(t, 5*time.Second)

	start := time.Now()
	require.NoError(t, n.VideoSetQualityFactor(0.5))
	require.Less(t, time.Since(start), time.Second)
}

func TestVideoGettersNotBlockedBySettleWindow(t *testing.T) {
	n, entered := newSettleTestNative(t, 5*time.Second)

	setDone := make(chan error, 1)
	go func() { setDone <- n.VideoSetQualityFactor(0.5) }()
	<-entered

	getters := map[string]func(){
		"VideoGetQualityFactor":   func() { _, _ = n.VideoGetQualityFactor() },
		"VideoGetStreamingStatus": func() { _ = n.VideoGetStreamingStatus() },
		"VideoGetEDID":            func() { _, _ = n.VideoGetEDID() },
		"VideoLogStatus":          func() { _, _ = n.VideoLogStatus() },
	}
	for name, get := range getters {
		start := time.Now()
		get()
		require.Less(t, time.Since(start), time.Second, name)
	}

	require.NoError(t, <-setDone)
}

func TestVideoSetQualityFactorRejectedInsideSettleWindow(t *testing.T) {
	n, entered := newSettleTestNative(t, 5*time.Second)

	require.NoError(t, n.VideoSetQualityFactor(0.5))
	<-entered

	err := n.VideoSetQualityFactor(0.8)
	require.EqualError(t, err, "the previous change hasn't been completed yet")
	require.Empty(t, entered, "rejected change must not reach the bridge")
}

func TestVideoSetQualityFactorAcceptedAfterSettleWindow(t *testing.T) {
	const window = 300 * time.Millisecond
	n, entered := newSettleTestNative(t, window)

	require.NoError(t, n.VideoSetQualityFactor(0.5))
	setDone := time.Now()
	<-entered
	require.EqualError(t, n.VideoSetQualityFactor(0.6), "the previous change hasn't been completed yet")

	// The window started before the first change returned.
	time.Sleep(time.Until(setDone.Add(2 * window)))

	require.NoError(t, n.VideoSetQualityFactor(0.8))
	<-entered
}

func TestVideoChangeReleasesSettleLockWhenBridgeFails(t *testing.T) {
	cases := map[string]func(*testing.T, *Native){
		"error": func(t *testing.T, n *Native) {
			videoSetStreamQualityFactorStub = func(float64) error { return errors.New("bridge failed") }
			require.EqualError(t, n.VideoSetQualityFactor(0.5), "bridge failed")
		},
		"panic": func(t *testing.T, n *Native) {
			videoSetStreamQualityFactorStub = func(float64) error { panic("bridge failed") }
			require.PanicsWithValue(t, "bridge failed", func() { _ = n.VideoSetQualityFactor(0.5) })
		},
	}
	for name, fail := range cases {
		t.Run(name, func(t *testing.T) {
			n, entered := newSettleTestNative(t, 5*time.Second)
			succeed := videoSetStreamQualityFactorStub

			fail(t, n)

			// A failed change opens no window, so the next one is accepted.
			videoSetStreamQualityFactorStub = succeed
			require.NoError(t, n.VideoSetQualityFactor(0.8))
			<-entered
		})
	}
}

func TestVideoSetEDIDWaitsOutSettleWindow(t *testing.T) {
	const window = 300 * time.Millisecond
	n, _ := newSettleTestNative(t, window)
	edids := stubActiveEDID(t)

	require.NoError(t, n.VideoSetQualityFactor(0.5))
	setDone := time.Now()

	// An EDID change inside the window waits for it instead of failing.
	require.NoError(t, n.VideoSetEDID(""))
	calls := edids.snapshot()
	require.Len(t, calls, 1)
	require.Equal(t, DefaultEDID, calls[0].edid)
	// The window started just before the quality change returned.
	require.GreaterOrEqual(t, calls[0].at.Sub(setDone), window-window/10)

	// The EDID change opens its own window.
	require.EqualError(t, n.VideoSetQualityFactor(0.8), "the previous change hasn't been completed yet")
}

func TestVideoGettersNotBlockedByWaitingEDIDChange(t *testing.T) {
	const window = time.Second
	n, _ := newSettleTestNative(t, window)
	edids := stubActiveEDID(t)

	require.NoError(t, n.VideoSetQualityFactor(0.5))

	edidDone := make(chan error, 1)
	go func() { edidDone <- n.VideoSetEDID("") }()
	time.Sleep(50 * time.Millisecond) // let the EDID change block on the window

	getters := map[string]func(){
		"VideoGetQualityFactor":   func() { _, _ = n.VideoGetQualityFactor() },
		"VideoGetStreamingStatus": func() { _ = n.VideoGetStreamingStatus() },
	}
	for name, get := range getters {
		start := time.Now()
		get()
		require.Less(t, time.Since(start), window/4, name)
	}
	require.Empty(t, edids.snapshot(), "EDID change must still be waiting")

	require.NoError(t, <-edidDone)
	require.Len(t, edids.snapshot(), 1)
}

func TestVideoSetDisabledEDIDWaitsOutSettleWindow(t *testing.T) {
	const window = 300 * time.Millisecond
	n, entered := newSettleTestNative(t, window)
	edids := stubActiveEDID(t)

	require.NoError(t, n.VideoSetQualityFactor(0.5))
	setDone := time.Now()

	// An active EDID change queues on the window first, then the disable.
	activeDone := make(chan error, 1)
	go func() { activeDone <- n.VideoSetEDID("") }()
	time.Sleep(50 * time.Millisecond)
	require.NoError(t, n.VideoSetEDID(DisabledEDID))
	require.NoError(t, <-activeDone)

	calls := edids.snapshot()
	require.Len(t, calls, 2)
	require.Equal(t, DefaultEDID, calls[0].edid, "disable must not jump ahead of the queued change")
	require.Equal(t, "", calls[1].edid)
	require.GreaterOrEqual(t, calls[0].at.Sub(setDone), window-window/10)
	// The disable also waits out the window the active EDID change opened.
	require.GreaterOrEqual(t, calls[1].at.Sub(calls[0].at), window-window/10)

	// Disabling the EDID opens no window of its own.
	require.NoError(t, n.VideoSetQualityFactor(0.8))
	<-entered
	<-entered
}

// TestVideoSetQualityFactorLatency reports and bounds how long a quality factor
// change blocks its caller, and how long a getter called 50 ms into the settle
// window waits, with the production settle window.
func TestVideoSetQualityFactorLatency(t *testing.T) {
	n, entered := newSettleTestNative(t, 5*time.Second)

	idleStart := time.Now()
	_, _ = n.VideoGetQualityFactor()
	idle := time.Since(idleStart)

	var wg sync.WaitGroup
	var getLatency time.Duration
	setStart := time.Now()
	wg.Go(func() {
		<-entered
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
	require.Less(t, setLatency, 100*time.Millisecond)
	require.Less(t, getLatency, 100*time.Millisecond)
}
