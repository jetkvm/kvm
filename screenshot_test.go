package kvm

import (
	"bytes"
	"cmp"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jetkvm/kvm/internal/native"
)

var screenshotTestJPEG = []byte{0xff, 0xd8, 0xff, 0xd9}

// snapshotNative is the capture of a screen of sourceW x sourceH pixels. It
// keeps the options of each snapshot, without the time it may wait, and makes
// an image of the size that the native snapshot makes: the crop, scaled down
// to fit the maxima, which are 1280x720 when the options give none.
type snapshotNative struct {
	native.EmptyNativeInterface
	sourceW, sourceH int
	requests         []native.SnapshotOptions
}

func (n *snapshotNative) VideoSnapshot(opts native.SnapshotOptions) (*native.Snapshot, error) {
	opts.Timeout = 0
	n.requests = append(n.requests, opts)
	width, height := n.sourceW, n.sourceH
	if opts.CropWidth != 0 && opts.CropHeight != 0 {
		width, height = opts.CropWidth, opts.CropHeight
	}
	maxW, maxH := cmp.Or(opts.MaxWidth, 1280), cmp.Or(opts.MaxHeight, 720)
	if width > maxW {
		width, height = maxW, height*maxW/width
	}
	if height > maxH {
		width, height = width*maxH/height, maxH
	}
	snapshot := &native.Snapshot{SourceWidth: n.sourceW, SourceHeight: n.sourceH, Width: width, Height: height}
	if !opts.FingerprintOnly {
		snapshot.JPEG = screenshotTestJPEG
	}
	return snapshot, nil
}

func useSnapshotNative(t *testing.T, sourceW, sourceH int) *snapshotNative {
	t.Helper()
	fake := &snapshotNative{sourceW: sourceW, sourceH: sourceH}
	previous := nativeInstance
	nativeInstance = fake
	t.Cleanup(func() { nativeInstance = previous })
	return fake
}

func (at *apiAccessTest) screenshot(secret, query string) (*httptest.ResponseRecorder, apiTestResponse) {
	at.t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/screenshot?"+query, nil)
	req.Header.Set("Authorization", "Bearer "+secret)
	rec := httptest.NewRecorder()
	at.router.ServeHTTP(rec, req)
	response := apiTestResponse{status: rec.Code}
	if rec.Code != http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
			at.t.Fatalf("response is not JSON: %s", rec.Body.String())
		}
	}
	return rec, response
}

func isScreenshotImage(rec *httptest.ResponseRecorder) bool {
	return rec.Code == http.StatusOK && rec.Header().Get("Content-Type") == "image/jpeg" &&
		bytes.Equal(rec.Body.Bytes(), screenshotTestJPEG)
}

func TestAPIScreenshotRefusesAnUnknownSize(t *testing.T) {
	at := setupAPIAccessTest(t)
	fake := useSnapshotNative(t, 1920, 1080)
	secret := at.token("view", 0)

	for _, query := range []string{
		"size=FULL",
		"size=large",
		"size=1920",
		"size=1920x1080",
		"size=full,full",
		"size=+full",
		"size=large&region=0,0,640,360",
	} {
		rec, got := at.screenshot(secret, query)
		if rec.Code != http.StatusBadRequest || got.Error.Code != -32602 || !strings.Contains(got.Error.Message, "size") {
			t.Errorf("%s: status %d, error %+v", query, rec.Code, got.Error)
		}
	}
	if len(fake.requests) != 0 {
		t.Errorf("refused calls took snapshots: %+v", fake.requests)
	}
}

func TestAPIScreenshotKeepsTheDefaultSize(t *testing.T) {
	at := setupAPIAccessTest(t)
	fake := useSnapshotNative(t, 1920, 1080)
	secret := at.token("view", 0)

	for _, query := range []string{"", "size="} {
		fake.requests = nil
		rec, _ := at.screenshot(secret, query)
		if !isScreenshotImage(rec) {
			t.Errorf("%q: status %d, %s", query, rec.Code, rec.Body.String())
		}
		// No maximum: the native default of 1280x720.
		if len(fake.requests) != 1 || fake.requests[0] != (native.SnapshotOptions{}) {
			t.Errorf("%q: snapshots %+v", query, fake.requests)
		}
	}
}

func TestAPIScreenshotFullSize(t *testing.T) {
	at := setupAPIAccessTest(t)
	fake := useSnapshotNative(t, 1920, 1080)
	secret := at.token("view", 0)

	rec, _ := at.screenshot(secret, "size=full")
	if !isScreenshotImage(rec) {
		t.Fatalf("status %d, %s", rec.Code, rec.Body.String())
	}
	// The largest capture is 1920 pixels on either side: nothing is scaled down.
	want := native.SnapshotOptions{MaxWidth: 1920, MaxHeight: 1920}
	if len(fake.requests) != 1 || fake.requests[0] != want {
		t.Errorf("snapshots %+v, want one %+v", fake.requests, want)
	}
}

func TestAPIScreenshotRegionAtFullSize(t *testing.T) {
	at := setupAPIAccessTest(t)
	fake := useSnapshotNative(t, 1920, 1080)
	secret := at.token("view", 0)

	for _, c := range []struct {
		query               string
		maxWidth, maxHeight int
	}{
		{"region=640,360,320,180", 0, 0},
		{"region=640,360,320,180&size=full", 1920, 1920},
		{"size=full&region=640,360,320,180", 1920, 1920},
	} {
		fake.requests = nil
		rec, _ := at.screenshot(secret, c.query)
		if !isScreenshotImage(rec) {
			t.Errorf("%s: status %d, %s", c.query, rec.Code, rec.Body.String())
			continue
		}
		if len(fake.requests) != 2 {
			t.Errorf("%s: snapshots %+v, want a probe and the region", c.query, fake.requests)
			continue
		}
		// The region is in pixels of the screenshot of the default size, so
		// the probe that maps it asks for no maximum.
		if probe := fake.requests[0]; !probe.FingerprintOnly || probe.MaxWidth != 0 || probe.MaxHeight != 0 {
			t.Errorf("%s: probe %+v", c.query, probe)
		}
		region := fake.requests[1]
		if region.FingerprintOnly || region.CropX != 960 || region.CropY != 540 || region.CropWidth != 480 ||
			region.CropHeight != 270 || region.MaxWidth != c.maxWidth || region.MaxHeight != c.maxHeight {
			t.Errorf("%s: region %+v", c.query, region)
		}
	}

	// Inside the full-size screenshot of 1920x1080, but not inside the one of
	// the default size.
	fake.requests = nil
	rec, got := at.screenshot(secret, "region=1280,0,640,360&size=full")
	if rec.Code != http.StatusBadRequest || got.Error.Code != -32602 || !strings.Contains(got.Error.Message, "1280x720") {
		t.Errorf("a region outside the default screenshot: status %d, error %+v", rec.Code, got.Error)
	}
	if len(fake.requests) != 1 || !fake.requests[0].FingerprintOnly {
		t.Errorf("a refused region took a picture: %+v", fake.requests)
	}
}
