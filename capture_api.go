package kvm

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jetkvm/kvm/internal/capture"
	"github.com/pion/webrtc/v4"
)

// captureManager serves on-device screenshots and recordings from the frames
// published by the native video callback (see videoFrames).
var captureManager = capture.NewManager(&videoFrames, nativeVideoSource{}, configuredCaptureMaxDuration)

// defaultRecordingDuration is used when the request names no duration.
const defaultRecordingDuration = 10 * time.Second

// configuredCaptureMaxDuration is the operator-configured recording ceiling.
// The capture package additionally clamps it to capture.HardMaxDuration.
func configuredCaptureMaxDuration() time.Duration {
	if config == nil || config.CaptureMaxDurationSec <= 0 {
		return capture.DefaultMaxDuration
	}
	return time.Duration(config.CaptureMaxDurationSec) * time.Second
}

func rpcGetCaptureMaxDuration() (int, error) {
	return int(captureManager.EffectiveMaxDuration() / time.Second), nil
}

func rpcSetCaptureMaxDuration(seconds int) error {
	max := int(capture.HardMaxDuration / time.Second)
	if seconds < 1 || seconds > max {
		return fmt.Errorf("invalid capture max duration: %d (must be 1-%d seconds)", seconds, max)
	}
	config.CaptureMaxDurationSec = seconds
	if err := SaveConfig(); err != nil {
		return fmt.Errorf("failed to save config: %w", err)
	}
	return nil
}

// nativeVideoSource makes sure the native pipeline is running for a capture.
//
// With a WebRTC session active the pipeline already belongs to that session,
// so it is left alone and its codec is reported. With none, the pipeline is
// started in H.264 and stopped again afterwards, mirroring what the first and
// last session do.
type nativeVideoSource struct{}

func (nativeVideoSource) Acquire(_ context.Context) (capture.Codec, func(), error) {
	videoPauseMu.Lock()
	defer videoPauseMu.Unlock()

	if osServicesOwnsVideo() {
		return "", nil, errors.New("OS Services is showing its own video; the host's display is not being captured")
	}
	if getActiveSessions() > 0 {
		codec := capture.CodecH264
		if s := currentSession; s != nil && s.codecMimeType == webrtc.MimeTypeH265 {
			codec = capture.CodecH265
		}
		return codec, func() {}, nil
	}

	stopVideoSleepModeTicker()
	if err := setHostDisplayAdvertised(true, "capture", false); err != nil {
		startVideoSleepModeTicker()
		return "", nil, err
	}
	_ = nativeInstance.VideoSetSleepMode(false)
	if err := nativeInstance.VideoSetCodecType(0); err != nil {
		startVideoSleepModeTicker()
		return "", nil, err
	}
	if err := nativeInstance.VideoStart(); err != nil {
		startVideoSleepModeTicker()
		return "", nil, err
	}

	return capture.CodecH264, func() {
		// A session that connected meanwhile now owns the pipeline.
		if getActiveSessions() > 0 {
			return
		}
		stopNativeVideo()
		_ = applyHostDisplayAdvertisement("capture_done")
		startVideoSleepModeTicker()
	}, nil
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

	w := &responseOnFirstWrite{c: c}
	if _, err := captureManager.Record(c.Request.Context(), w, d); err != nil {
		if !w.wrote {
			apiLogger.Warn().Err(err).Str("token", token.Name).Msg("recording failed")
			abortCaptureError(c, err)
			return
		}
		// Headers are gone; the truncated stream is all we can signal.
		apiLogger.Warn().Err(err).Str("token", token.Name).Msg("recording ended early")
	}
	reportAPIActivity(token, "Recorded video", nil, false)
}
