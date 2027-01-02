package kvm

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jetkvm/kvm/internal/capture"
	"github.com/pion/webrtc/v4"
)

// captureManager serves on-device screenshots and recordings from the frames
// published by the native video callback (see videoFrames).
var captureManager = func() *capture.Manager {
	m := capture.NewManager(&videoFrames, nativeVideoSource{}, configuredCaptureMaxDuration)
	m.Interruptions = captureInterruptions.Load
	return m
}()

// defaultRecordingDuration is used when the request names no duration.
const defaultRecordingDuration = 10 * time.Second

// configuredCaptureMaxDuration is the operator-configured recording ceiling.
// The capture package additionally clamps it to capture.HardMaxDuration.
func configuredCaptureMaxDuration() time.Duration {
	configLock.Lock()
	seconds := 0
	if config != nil {
		seconds = config.CaptureMaxDurationSec
	}
	configLock.Unlock()
	if seconds <= 0 {
		return capture.DefaultMaxDuration
	}
	return time.Duration(seconds) * time.Second
}

func rpcGetCaptureMaxDuration() (int, error) {
	return int(captureManager.EffectiveMaxDuration() / time.Second), nil
}

// captureSetterMu makes one change of the limit (write, save, and rollback if
// the save fails) a unit, so a rollback can never undo another request's value
// that happens to be the same number. configLock is not held across the save.
var captureSetterMu sync.Mutex

func rpcSetCaptureMaxDuration(seconds int) error {
	max := int(capture.HardMaxDuration / time.Second)
	if seconds < 1 || seconds > max {
		return fmt.Errorf("invalid capture max duration: %d (must be 1-%d seconds)", seconds, max)
	}
	captureSetterMu.Lock()
	defer captureSetterMu.Unlock()
	// SaveConfig takes configLock itself, so the write is locked separately.
	configLock.Lock()
	previous := config.CaptureMaxDurationSec
	config.CaptureMaxDurationSec = seconds
	configLock.Unlock()
	if err := SaveConfig(); err != nil {
		// Do not leave the live limit changed when the change was not kept: a
		// later, unrelated save would persist it.
		configLock.Lock()
		config.CaptureMaxDurationSec = previous
		configLock.Unlock()
		return fmt.Errorf("failed to save config: %w", err)
	}
	return nil
}

// captureLeases counts recordings that need the native video pipeline to keep
// running. It is changed only under videoPauseMu but read lock-free, so the
// session, screenshot, sleep-mode and display code can consult it without
// taking that lock (and without lock-ordering trouble).
var captureLeases atomic.Int32

// captureHoldsVideo reports whether a recording is using the video pipeline.
// While it does, nothing else may stop the pipeline, put the sensor to sleep
// or hide the host display.
func captureHoldsVideo() bool { return captureLeases.Load() > 0 }

// nativeCallTimeout is how long acquiring or releasing the pipeline may wait on
// the native process before giving up. The native calls take no context, so a
// stuck one is abandoned rather than cancelled; the point is to never hold the
// capture slot or an API request on it. VideoStart alone waits up to
// extraLockTimeout (5s) for a sleeping capture chip to re-lock, so this must be
// comfortably longer than that.
const nativeCallTimeout = 15 * time.Second

// captureInterruptions counts times something else deliberately stopped the
// pipeline under a recording (an upload or virtual media dialog that needs the
// encoder). A recording that sees it change reports itself incomplete.
var captureInterruptions atomic.Uint64

func withTimeout(name string, fn func() error) error {
	_, err := callBounded(name, fn)
	return err
}

// callBounded runs fn and gives up waiting after nativeCallTimeout. On a timeout
// the call is still running, and late receives its result when it finishes, so
// the caller can reconcile whatever it does after the caller has moved on. late
// is nil when fn finished in time.
func callBounded(name string, fn func() error) (late <-chan error, err error) {
	done := make(chan error, 1)
	go func() { done <- fn() }()
	select {
	case err := <-done:
		return nil, err
	case <-time.After(nativeCallTimeout):
		return done, fmt.Errorf("%s timed out after %s", name, nativeCallTimeout)
	}
}

// settleAfterAbandonedStart reconciles the pipeline after a native call (a
// start, or waking the capture chip) that timed out and finished later. The
// caller had already moved on, so nothing else would notice that it went
// through. It leaves video alone while a recording or another owner needs it.
func settleAfterAbandonedStart(late <-chan error) {
	if late == nil {
		return
	}
	go func() {
		<-late
		screenshotMu.Lock()
		defer screenshotMu.Unlock()
		videoPauseMu.Lock()
		defer videoPauseMu.Unlock()
		settleVideoLocked("capture_failed")
	}()
}

// stopVideoBounded stops the pipeline without waiting forever. A stop that
// finishes late may land after something else started the pipeline: a viewer
// is brought back by settling again, and a newer recording has been cut short
// (it is counted so its clip says so) and gets its pipeline restarted. The
// caller holds screenshotMu and videoPauseMu.
func stopVideoBounded() {
	late, err := callBounded("stopping video", nativeInstance.VideoStop)
	if err == nil || late == nil {
		return
	}
	go func() {
		<-late
		screenshotMu.Lock()
		defer screenshotMu.Unlock()
		videoPauseMu.Lock()
		defer videoPauseMu.Unlock()
		if captureHoldsVideo() {
			captureInterruptions.Add(1)
			// Restart only if nothing needs the encoder down now: not for an
			// upload or virtual media pause, nor while OS Services owns video.
			if (videoPausedBy == nil || videoPauseForHiddenTab) && !osServicesOwnsVideo() {
				restarted, _ := callBounded("restarting video", nativeInstance.VideoStart)
				settleAfterAbandonedStart(restarted)
			}
			return
		}
		settleVideoLocked("capture_failed")
	}()
}

// lockContext takes mu unless ctx ends first, so a request that gave up does
// not queue behind a lock another owner is holding.
func lockContext(ctx context.Context, mu *sync.Mutex) error {
	for !mu.TryLock() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Millisecond):
		}
	}
	return nil
}

// settleVideoLocked puts the pipeline in the state it should have when nothing
// is recording: stopped if no viewer is connected and no screenshot hold needs
// it, or stopped for a viewer whose tab is hidden. It stops nothing that
// another owner needs. The caller holds screenshotMu and videoPauseMu, in that
// order, and every native call is bounded.
func settleVideoLocked(reason string) {
	if captureHoldsVideo() {
		return
	}
	// A screenshot hold or a VNC viewer keeps the pipeline running, so it is not
	// stopped here; but a connected viewer still gets its codec back below.
	otherOwner := !screenshotUntil.IsZero() || vncVideoHeld.Load()
	if getActiveSessions() > 0 {
		// A viewer is connected. If it paused the video, that pause may have been
		// set aside while recording (a hidden tab), or undone by a start that
		// finished late (any pause, including an upload or virtual media dialog
		// that needs the encoder down); apply it again now. Stopping is harmless
		// when the video is already down.
		if videoPausedBy != nil {
			if !otherOwner {
				stopVideoBounded()
			}
			return
		}
		// Bring the viewer's video back as it should be: its codec, if it
		// negotiated one the recording could not use, and running, if a stop
		// during the recording (a pause that has since cleared, say) left it
		// without frames. Starting a running pipeline does nothing.
		if s := currentSession; s != nil {
			late, _ := callBounded("restoring the viewer's video", func() error {
				startNativeVideoLocked(s)
				return nil
			})
			settleAfterAbandonedStart(late)
		}
		return
	}
	if otherOwner {
		return
	}
	stopVideoBounded()
	_ = withTimeout("restoring the display", func() error {
		return applyHostDisplayAdvertisement(reason)
	})
	startVideoSleepModeTicker()
}

// nativeVideoSource makes sure the native pipeline runs for a recording.
//
// With a WebRTC session the pipeline already belongs to it and is left running,
// but the recording still takes a lease so the pipeline is not stopped under it
// if that session closes. With none, the pipeline is started in H.264. Either
// way, when the last lease goes and no session is connected, the pipeline is
// stopped again. The decision to stop is made under videoPauseMu, the lock a
// connecting session starts video under, so a session that connects meanwhile
// is never left without frames.
type nativeVideoSource struct{}

func (nativeVideoSource) Acquire(ctx context.Context) (capture.Codec, func(), error) {
	if err := lockContext(ctx, &videoPauseMu); err != nil {
		return "", nil, err
	}
	defer videoPauseMu.Unlock()

	if osServicesOwnsVideo() {
		return "", nil, errors.New("OS Services is showing its own video; the host's display is not being captured")
	}

	codec := capture.CodecH264
	if getActiveSessions() > 0 {
		if s := currentSession; s != nil && s.codecMimeType == webrtc.MimeTypeH265 {
			codec = capture.CodecH265
		}
		// The viewer paused the video: a hidden tab only saves resources, so the
		// recording restarts it (releaseCaptureLease puts the pause back); an
		// upload or virtual media dialog needs the encoder down.
		if videoPausedBy != nil {
			if !videoPauseForHiddenTab {
				return "", nil, errors.New("video is paused while a person uploads a file or has the virtual media dialog open in the web UI")
			}
			if late, err := callBounded("starting video", nativeInstance.VideoStart); err != nil {
				settleAfterAbandonedStart(late)
				return "", nil, err
			}
		}
	} else if err := startNativeVideoForCaptureLocked(); err != nil {
		return "", nil, err
	}

	captureLeases.Add(1)
	// Released in the background: the release waits for the same locks other
	// owners hold, and the recording slot must not stay taken behind them. A
	// recording that starts meanwhile just takes another lease.
	return codec, func() { go releaseCaptureLease() }, nil
}

// startNativeVideoForCaptureLocked starts the pipeline in H.264 with no session
// connected. The caller holds videoPauseMu. On failure the host display
// advertisement and sleep ticker are put back as they were.
func startNativeVideoForCaptureLocked() error {
	stopVideoSleepModeTicker()
	// Every native call here is bounded, rollback included: a stuck native stop
	// holds the native video lock, which the EDID call in the rollback needs.
	undo := func() {
		_ = withTimeout("restoring the display", func() error {
			return applyHostDisplayAdvertisement("capture_failed")
		})
		startVideoSleepModeTicker()
	}
	if err := withTimeout("advertising the display", func() error {
		return setHostDisplayAdvertised(true, "capture", false)
	}); err != nil {
		undo()
		return err
	}
	// An abandoned wake can finish after the idle timer has put the chip back to
	// sleep, which would leave it awake with nobody using it; settle reconciles.
	late, _ := callBounded("waking the capture chip", func() error { return nativeInstance.VideoSetSleepMode(false) })
	settleAfterAbandonedStart(late)
	// The codec setter only changes the setting, and starting an encoder that is
	// already running is a no-op. After an H.265 viewer leaves, a screenshot can
	// have started the encoder with the retained H.265 setting, so stop it first
	// and let it come back up in H.264.
	var current int
	if err := withTimeout("reading the video codec", func() (err error) {
		current, err = nativeInstance.VideoGetCodecType()
		return err
	}); err != nil {
		undo()
		return err
	}
	if current != 0 {
		if err := withTimeout("stopping the H.265 encoder", nativeInstance.VideoStop); err != nil {
			undo()
			return err
		}
	}
	if err := withTimeout("setting the video codec", func() error { return nativeInstance.VideoSetCodecType(0) }); err != nil {
		undo()
		return err
	}
	// Keep the tracker in step so the next viewer does not stop a pipeline that
	// is already in the codec it needs, or skip a switch it does need.
	nativeVideoCodec.Store(videoCodecH264)
	if late, err := callBounded("starting video", nativeInstance.VideoStart); err != nil {
		undo()
		settleAfterAbandonedStart(late)
		return err
	}
	return nil
}

func releaseCaptureLease() {
	// Lock order is screenshotMu, then videoPauseMu, as in the screenshot code.
	// Everything below, the display change included, happens under both: a
	// screenshot hold cannot expire, and a screenshot cannot start, between
	// reading the hold and acting on it. (Expiry skips its own stop while a
	// lease is held, so this release must be the one to stop.) Each native call
	// is bounded, so a stuck native process delays this by at most a few
	// timeouts instead of forever.
	screenshotMu.Lock()
	defer screenshotMu.Unlock()
	videoPauseMu.Lock()
	defer videoPauseMu.Unlock()

	if captureLeases.Add(-1) > 0 {
		return
	}
	settleVideoLocked("capture_done")
}

func captureAPIError(err error) *apiError {
	e := &apiError{Status: http.StatusServiceUnavailable, Code: -32603, Message: err.Error()}
	switch {
	case errors.Is(err, capture.ErrBusy):
		e.Status = http.StatusTooManyRequests
	case errors.Is(err, capture.ErrDurationTooLong), errors.Is(err, capture.ErrInvalidDuration):
		e.Status, e.Code = http.StatusBadRequest, -32602
	case errors.Is(err, capture.ErrUnsupportedCodec):
		e.Status = http.StatusConflict
	case errors.Is(err, capture.ErrNoKeyframe):
		e.Status = http.StatusGatewayTimeout
	}
	return e
}

func abortCaptureError(c *gin.Context, err error) {
	apiErr := captureAPIError(err)
	if apiErr.Status == http.StatusTooManyRequests {
		c.Header("Retry-After", "5")
	}
	writeAPIError(c, nil, apiErr)
}

// captureStatusTrailer is the HTTP trailer that says whether a clip is complete.
const captureStatusTrailer = "X-Capture-Status"

// responseOnFirstWrite lets a handler still return a JSON error if the
// recording fails before any video was written.
type responseOnFirstWrite struct {
	c     *gin.Context
	wrote bool
}

func (w *responseOnFirstWrite) Write(p []byte) (int, error) {
	if !w.wrote {
		w.wrote = true
		w.c.Header("Cache-Control", "no-store")
		w.c.Header("X-Capture-Format", "h264-annexb")
		w.c.Header("Content-Type", "video/h264")
		w.c.Status(http.StatusOK)
	}
	return w.c.Writer.Write(p)
}

// handleAPIRecording streams an Annex-B H.264 clip of the connected computer's
// screen. ?duration= is in seconds and must not exceed the configured maximum.
// The call needs the View role.
func handleAPIRecording(c *gin.Context) {
	token, apiErr := authenticateAPIToken(c.GetHeader("Authorization"))
	if apiErr != nil {
		writeAPIError(c, nil, apiErr)
		return
	}

	d := defaultRecordingDuration
	if max := captureManager.EffectiveMaxDuration(); d > max {
		d = max
	}
	if v := c.Query("duration"); v != "" {
		parsed, err := capture.ParseDuration(v, captureManager.EffectiveMaxDuration())
		if err != nil {
			abortCaptureError(c, err)
			return
		}
		d = parsed
	}

	// A client that stops reading must not pin the capture slot.
	rc := http.NewResponseController(c.Writer)
	_ = rc.SetWriteDeadline(time.Now().Add(d + 15*time.Second))

	// Once video is flowing the status line is already sent, so a clip that ends
	// early is reported in a trailer instead.
	c.Header("Trailer", captureStatusTrailer)
	w := &responseOnFirstWrite{c: c}
	if _, err := captureManager.Record(c.Request.Context(), w, d); err != nil {
		if !w.wrote {
			c.Writer.Header().Del("Trailer")
			apiLogger.Warn().Err(err).Str("token", token.Name).Msg("recording failed")
			abortCaptureError(c, err)
			return
		}
		apiLogger.Warn().Err(err).Str("token", token.Name).Msg("recording ended early")
		c.Writer.Header().Set(captureStatusTrailer, "incomplete: "+err.Error())
	} else {
		c.Writer.Header().Set(captureStatusTrailer, "complete")
	}
	reportAPIActivity(token, "Recorded video", nil, false)
}
