package kvm

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/jetkvm/kvm/internal/native"
)

const (
	screenshotFrameTimeout = 500 * time.Millisecond
	screenshotStartTimeout = 8 * time.Second
	screenshotVideoHold    = 30 * time.Second
	screenshotRegionMin    = 32
	// The largest screenshot: JETKVM_VIDEO_SNAPSHOT_MAX_WIDTH and
	// JETKVM_VIDEO_SNAPSHOT_MAX_HEIGHT of the native snapshot.
	screenshotMaxWidth  = 1280
	screenshotMaxHeight = 720
)

var (
	errScreenshotPaused   = errors.New("a screenshot is not available while a person uploads a file or has the virtual media dialog open in the web UI. Try again when that is done")
	errScreenshotNoSignal = errors.New("the connected computer sends no picture")
	screenshotMu          sync.Mutex
	screenshotUntil       time.Time
)

func startScreenshotVideo() bool {
	screenshotMu.Lock()
	defer screenshotMu.Unlock()
	videoPauseMu.Lock()
	defer videoPauseMu.Unlock()
	if videoPausedBy != nil && !videoPauseForHiddenTab {
		return false
	}

	stopVideoSleepModeTicker()
	_ = setHostDisplayAdvertised(true, "screenshot", false)
	_ = nativeInstance.VideoStart()
	if screenshotUntil.IsZero() {
		time.AfterFunc(screenshotVideoHold, releaseScreenshotVideo)
	}
	screenshotUntil = time.Now().Add(screenshotVideoHold)
	return true
}

func extendScreenshotVideo() {
	screenshotMu.Lock()
	defer screenshotMu.Unlock()
	if !screenshotUntil.IsZero() {
		screenshotUntil = time.Now().Add(screenshotVideoHold)
	}
}

func releaseScreenshotVideo() {
	screenshotMu.Lock()
	defer screenshotMu.Unlock()

	if rest := time.Until(screenshotUntil); rest > 0 {
		time.AfterFunc(rest, releaseScreenshotVideo)
		return
	}
	screenshotUntil = time.Time{}
	if !stopVideoUnlessBrowserWatches() {
		return
	}
	if getActiveSessions() == 0 {
		_ = applyHostDisplayAdvertisement("screenshot_done")
		startVideoSleepModeTicker()
	}
}

func stopVideoUnlessBrowserWatches() bool {
	videoPauseMu.Lock()
	defer videoPauseMu.Unlock()
	if getActiveSessions() > 0 && videoPausedBy == nil {
		return false
	}
	_ = nativeInstance.VideoStop()
	return true
}

func captureScreenshot(token *APIToken, opts native.SnapshotOptions) (*native.Snapshot, error) {
	// A region lookup may have waited for guest capture and the display
	// may have switched sources in the meantime.
	if apiErr := apiAccessError(token); apiErr != nil {
		return nil, apiErr
	}
	if osServicesOwnsVideo() {
		return osServicesScreenshot(token, opts, 0)
	}

	// After an idle timeout use HDMI if it works. Recover guest capture
	// only if the physical source cannot supply a frame.
	snapshot, err := captureNativeScreenshot(opts)
	if err != nil && retryGuestSnapshot(err) {
		return osServicesScreenshot(token, opts, 0)
	}
	return snapshot, err
}

func retryGuestSnapshot(err error) bool {
	return errors.Is(err, errScreenshotNoSignal) && osServicesSnapshotSource()
}

func captureNativeScreenshot(opts native.SnapshotOptions) (*native.Snapshot, error) {
	extendScreenshotVideo()
	opts.Timeout = screenshotFrameTimeout
	snapshot, err := nativeInstance.VideoSnapshot(opts)
	if !errors.Is(err, native.ErrSnapshotNoFrame) {
		return snapshot, err
	}

	if !startScreenshotVideo() {
		return nil, errScreenshotPaused
	}
	opts.Timeout = screenshotStartTimeout
	snapshot, err = nativeInstance.VideoSnapshot(opts)
	if errors.Is(err, native.ErrSnapshotNoFrame) {
		if state := lastVideoState; state.Error != "" {
			return nil, fmt.Errorf("%w: %s", errScreenshotNoSignal, state.Error)
		}
		return nil, errScreenshotNoSignal
	}
	return snapshot, err
}

type screenView struct {
	sourceW, sourceH int
	viewW, viewH     int
}

func currentScreenView() (*screenView, error) {
	if osServicesOwnsVideo() {
		return osServicesScreenView()
	}
	snapshot, err := captureNativeScreenshot(native.SnapshotOptions{FingerprintOnly: true})
	if err != nil {
		if retryGuestSnapshot(err) {
			return osServicesScreenView()
		}
		return nil, err
	}
	return &screenView{sourceW: snapshot.SourceWidth, sourceH: snapshot.SourceHeight, viewW: snapshot.Width, viewH: snapshot.Height}, nil
}

// shows tells if the snapshot is of a screen with the size of the view. A
// crop that was made for another size shows another part of the screen.
func (v *screenView) shows(snapshot *native.Snapshot) error {
	if snapshot.SourceWidth != v.sourceW || snapshot.SourceHeight != v.sourceH {
		return errors.New("the screen changed its size. Take a new screenshot")
	}
	return nil
}

func (v *screenView) region(x, y, width, height int) (native.SnapshotOptions, error) {
	if width < 1 || height < 1 || x < 0 || y < 0 || x > v.viewW-width || y > v.viewH-height {
		return native.SnapshotOptions{}, fmt.Errorf("the region must be inside the %dx%d screenshot", v.viewW, v.viewH)
	}
	cropW := min(v.sourceW, max(screenshotRegionMin, width*v.sourceW/v.viewW))
	cropH := min(v.sourceH, max(screenshotRegionMin, height*v.sourceH/v.viewH))
	return native.SnapshotOptions{
		CropX:      min(x*v.sourceW/v.viewW, v.sourceW-cropW),
		CropY:      min(y*v.sourceH/v.viewH, v.sourceH-cropH),
		CropWidth:  cropW,
		CropHeight: cropH,
	}, nil
}

// viewArea is the part of the screenshot that a crop of the source shows:
// each pixel of the screenshot that the crop touches.
func (v *screenView) viewArea(crop native.SnapshotOptions) [4]int {
	left := crop.CropX * v.viewW / v.sourceW
	top := crop.CropY * v.viewH / v.sourceH
	right := ((crop.CropX+crop.CropWidth)*v.viewW + v.sourceW - 1) / v.sourceW
	bottom := ((crop.CropY+crop.CropHeight)*v.viewH + v.sourceH - 1) / v.sourceH
	return [4]int{left, top, right - left, bottom - top}
}

func parseScreenshotRegion(raw string) (region [4]int, err error) {
	parts := strings.Split(raw, ",")
	if len(parts) != len(region) {
		return region, errors.New("region must be x,y,width,height in pixels of the screenshot")
	}
	for i, part := range parts {
		if region[i], err = strconv.Atoi(strings.TrimSpace(part)); err != nil {
			return region, errors.New("region must be x,y,width,height in pixels of the screenshot")
		}
	}
	return region, nil
}

func handleAPIScreenshot(c *gin.Context) {
	token, apiErr := authenticateAPIToken(c.GetHeader("Authorization"))
	if apiErr != nil {
		writeAPIError(c, nil, apiErr)
		return
	}
	badRequest := func(err error) {
		writeAPIError(c, nil, &apiError{Status: http.StatusBadRequest, Code: -32602, Message: err.Error()})
	}
	unavailable := func(err error) {
		var denied *apiError
		if errors.As(err, &denied) {
			writeAPIError(c, nil, denied)
			return
		}
		apiLogger.Warn().Err(err).Str("token", token.Name).Msg("screenshot failed")
		writeAPIError(c, nil, &apiError{Status: http.StatusServiceUnavailable, Code: -32603, Message: err.Error()})
	}

	var opts native.SnapshotOptions
	var view *screenView
	if raw := c.Query("region"); raw != "" {
		region, err := parseScreenshotRegion(raw)
		if err != nil {
			badRequest(err)
			return
		}
		if view, err = currentScreenView(); err != nil {
			unavailable(err)
			return
		}
		if opts, err = view.region(region[0], region[1], region[2], region[3]); err != nil {
			badRequest(err)
			return
		}
	}
	snapshot, err := captureScreenshot(token, opts)
	if err == nil && view != nil {
		err = view.shows(snapshot)
	}
	if err != nil {
		unavailable(err)
		return
	}
	if apiErr := apiAccessError(token); apiErr != nil {
		writeAPIError(c, nil, apiErr)
		return
	}
	reportAPIActivity(token, "Took a screenshot", nil, false)
	c.Header("Cache-Control", "no-store")
	c.Data(http.StatusOK, "image/jpeg", snapshot.JPEG)
}
