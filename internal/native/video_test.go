//go:build !linux || !arm || !cgo

package native

import (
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
		"VideoSetEDID(disabled)":  func() { _ = n.VideoSetEDID(DisabledEDID) },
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
	const window = 100 * time.Millisecond
	n, entered := newSettleTestNative(t, window)

	start := time.Now()
	require.NoError(t, n.VideoSetQualityFactor(0.5))
	<-entered
	require.Error(t, n.VideoSetQualityFactor(0.6))

	// Wait out the settle window measured from the first change.
	time.Sleep(time.Until(start.Add(2 * window)))

	require.NoError(t, n.VideoSetQualityFactor(0.8))
	<-entered
}

func TestVideoSetEDIDWaitsOutSettleWindow(t *testing.T) {
	const window = 200 * time.Millisecond
	n, _ := newSettleTestNative(t, window)

	var edids []string
	prevStatus, prevSetEDID := videoGetStreamingStatusStub, videoSetEDIDStub
	videoGetStreamingStatusStub = func() VideoStreamingStatus { return VideoStreamingStatusActive }
	videoSetEDIDStub = func(edid string) error {
		edids = append(edids, edid)
		return nil
	}
	t.Cleanup(func() {
		videoGetStreamingStatusStub, videoSetEDIDStub = prevStatus, prevSetEDID
	})

	start := time.Now()
	require.NoError(t, n.VideoSetQualityFactor(0.5))

	// An EDID change inside the window waits for it instead of failing.
	require.NoError(t, n.VideoSetEDID(""))
	require.GreaterOrEqual(t, time.Since(start), window)
	require.Equal(t, []string{DefaultEDID}, edids)

	// The EDID change opens its own window.
	require.EqualError(t, n.VideoSetQualityFactor(0.8), "the previous change hasn't been completed yet")
}

// TestVideoSetQualityFactorLatency reports how long a quality factor change
// blocks its caller, and how long a getter started 50 ms into the change waits,
// with the production settle window.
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
	t.Logf("concurrent VideoGetQualityFactor latency (started 50ms in): %v", getLatency)
	t.Logf("idle VideoGetQualityFactor latency: %v", idle)
}
