package osservices

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
)

// video.snapshot, video.image and the accessibility service, with the
// layouts of PROTOCOL.md.

// imageMsg is a video.image: request_id, status, flags, reserved, then
// frame_width, frame_height, x, y, width, height, image_width, image_height
// and the data.
func imageMsg(id uint32, status, flags byte, fields [8]uint16, data []byte) []byte {
	head := cat(le32(id), []byte{status, flags, 0, 0})
	for _, f := range fields {
		head = append(head, le16(f)...)
	}
	return wireMsg(svcVideo, kVideoImage, head, data)
}

// snapshotOpen: an open session with video registered with bit 3 of
// codec_flags, nothing written since.
func snapshotOpen(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t, hooksServices, defaultSettings())
	h.openSession()
	h.videoFlags = 1 | 8
	h.registerVideo(3840, 2160, 60)
	h.expectVideoConfig(false, 2560, 1440, videoKbps1440p, 60)
	return h
}

func (h *harness) expectSnapshotFailed(id uint32) {
	h.t.Helper()
	if len(h.f.images) != 1 || h.f.images[0].requestID != id || h.f.images[0].image.Answered ||
		h.f.images[0].image.Status != SnapshotFailed {
		h.t.Fatalf("snapshot events %+v, want request %d failed", h.f.images, id)
	}
}

func TestSnapshot(t *testing.T) {
	h := newHarness(t, hooksServices, defaultSettings())
	h.openSession()
	params := SnapshotParams{X: 10, Y: 20, Width: 640, Height: 360, MaxWidth: 1280, MaxHeight: 720, SettleMS: 1200}
	if id, status := h.s.SnapshotRequest(params); id != 0 || status != SnapshotUnavailable {
		t.Fatalf("before video registers: %d %v", id, status)
	}
	// Without bit 3 the sender does not answer snapshots.
	h.registerVideo(3840, 2160, 60)
	h.expect(svcVideo, kVideoConfig)
	if id, status := h.s.SnapshotRequest(params); id != 0 || status != SnapshotUnavailable {
		t.Fatalf("without bit 3: %d %v", id, status)
	}
	h.videoFlags = 1 | 8
	h.registerVideo(3840, 2160, 60)
	h.expect(svcVideo, kVideoConfig)

	id, status := h.s.SnapshotRequest(params)
	if id == 0 || status != SnapshotOK {
		t.Fatalf("request: %d %v", id, status)
	}
	m := h.expect(svcVideo, kVideoSnapshot)
	want := cat(le32(id), le16(10), le16(20), le16(640), le16(360), le16(1280), le16(720), le16(1200), le16(0))
	if !bytes.Equal(m.payload, want) {
		t.Fatalf("video.snapshot % x, want % x", m.payload, want)
	}
	// One snapshot at a time.
	if other, status := h.s.SnapshotRequest(params); other != 0 || status != SnapshotBusy {
		t.Fatalf("a second request: %d %v", other, status)
	}
	h.expectNone()

	// The answer in three messages, the first with the most data a message
	// carries, fed across USB reads.
	image := make([]byte, 65512*2+100)
	for i := range image {
		image[i] = byte(i * 7)
	}
	fields := [8]uint16{1920, 1080, 10, 20, 640, 360, 640, 360}
	h.feedChunked(cat(
		imageMsg(id, 0, 1|2, fields, image[:65512]),
		imageMsg(id, 0, 1|2, fields, image[65512:2*65512]),
		imageMsg(id, 0, 2, fields, image[2*65512:]),
	), 4096)
	if len(h.f.images) != 1 || h.s.Counters.ServiceFaults != 0 {
		t.Fatalf("%d events, %d faults", len(h.f.images), h.s.Counters.ServiceFaults)
	}
	e := h.f.images[0]
	got := e.image
	if e.requestID != id || !got.Answered || got.Status != SnapshotOK || !got.Still || got.FrameWidth != 1920 ||
		got.FrameHeight != 1080 || got.X != 10 || got.Y != 20 || got.Width != 640 || got.Height != 360 ||
		got.ImageWidth != 640 || got.ImageHeight != 360 || !bytes.Equal(got.JPEG, image) {
		t.Fatalf("answer %+v (%d bytes)", e, len(got.JPEG))
	}
	// A repeated answer is ignored.
	h.feed(imageMsg(id, 0, 0, fields, []byte{1}))
	if len(h.f.images) != 1 || h.s.Counters.ServiceFaults != 0 {
		t.Fatalf("a repeated answer counted")
	}

	// Each status reaches the platform; the next request has a new ID.
	next, _ := h.s.SnapshotRequest(SnapshotParams{})
	if next == 0 || next == id {
		t.Fatalf("next ID %d after %d", next, id)
	}
	if m := h.expect(svcVideo, kVideoSnapshot); !bytes.Equal(m.payload, cat(le32(next), make([]byte, 16))) {
		t.Fatalf("full-frame video.snapshot % x", m.payload)
	}
	h.feed(imageMsg(next, 1, 0, [8]uint16{}, nil))
	if e := h.f.images[1]; e.requestID != next || !e.image.Answered || e.image.Status != SnapshotUnavailable {
		t.Fatalf("Unavailable: %+v", e)
	}
	if id, status := h.s.SnapshotRequest(SnapshotParams{Width: 10}); id != 0 || status != SnapshotFailed {
		t.Fatalf("an area without a height: %d %v", id, status)
	}
	h.expectNone()
}

// The KVM stops waiting 5 seconds after the end of settle_ms, and ignores a
// late answer.
func TestSnapshotTimeout(t *testing.T) {
	h := snapshotOpen(t)
	id, _ := h.s.SnapshotRequest(SnapshotParams{SettleMS: 1200})
	h.expect(svcVideo, kVideoSnapshot)
	h.f.now += 1200 + 5000 - 1
	h.tick()
	if len(h.f.images) != 0 {
		t.Fatalf("abandoned before settle_ms and 5 s")
	}
	h.f.now++
	h.tick()
	h.expectSnapshotFailed(id)
	h.feed(imageMsg(id, 2, 0, [8]uint16{}, nil))
	if len(h.f.images) != 1 || h.s.Counters.ServiceFaults != 0 || !h.s.SnapshotAvailable() {
		t.Fatalf("late answer: %d events, %d faults", len(h.f.images), h.s.Counters.ServiceFaults)
	}
	if next, status := h.s.SnapshotRequest(SnapshotParams{}); next == 0 || status != SnapshotOK {
		t.Fatalf("after the timeout: %d %v", next, status)
	}
}

// A cancelled snapshot ends without a call, and the next request goes out.
func TestSnapshotCancel(t *testing.T) {
	h := snapshotOpen(t)
	id, _ := h.s.SnapshotRequest(SnapshotParams{})
	h.expect(svcVideo, kVideoSnapshot)
	h.s.SnapshotCancel(id + 1)
	if other, status := h.s.SnapshotRequest(SnapshotParams{}); other != 0 || status != SnapshotBusy {
		t.Fatalf("after the cancel of another ID: %d %v", other, status)
	}
	h.s.SnapshotCancel(id)
	next, status := h.s.SnapshotRequest(SnapshotParams{})
	if next == 0 || next == id || status != SnapshotOK {
		t.Fatalf("after the cancel: %d %v", next, status)
	}
	h.expect(svcVideo, kVideoSnapshot)
	// The late answer to the cancelled request does not end the next one.
	h.feed(imageMsg(id, 2, 0, [8]uint16{}, nil))
	if len(h.f.images) != 0 || h.s.Counters.ServiceFaults != 0 {
		t.Fatalf("late answer: %d events, %d faults", len(h.f.images), h.s.Counters.ServiceFaults)
	}
}

// An open snapshot fails when the session, the video registration or its
// snapshot bit goes away.
func TestSnapshotFailsWithItsService(t *testing.T) {
	cases := []struct {
		name string
		end  func(h *harness)
	}{
		{"session ends", func(h *harness) { h.s.End("test") }},
		{"video faults", func(h *harness) { h.send(svcVideo, kVideoStatus, make([]byte, 31)) }},
		{"video withdrawn", func(h *harness) { h.withdrawVideo() }},
		{"registered without bit 3", func(h *harness) {
			h.videoFlags = 1
			h.registerVideo(3840, 2160, 60)
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := snapshotOpen(t)
			id, _ := h.s.SnapshotRequest(SnapshotParams{})
			c.end(h)
			h.expectSnapshotFailed(id)
		})
	}
}

// A stream of another size ends an open snapshot without a fault, and the
// answer that the sender made from the stream before is ignored. A new
// stream of the same size keeps the snapshot.
func TestSnapshotEndsWithTheSizeOfItsStream(t *testing.T) {
	h := videoOpen(t, settings1080p())
	h.videoFlags = 1 | 8
	h.registerVideo(3840, 2160, 60)
	h.s.DisplayStatus(true, true)
	h.expectVideoConfig(true, 1920, 1080, videoKbps1080p, 60)
	h.videoStatus(true, true, 1920, 1080, 30, 0)
	id, _ := h.s.SnapshotRequest(SnapshotParams{})
	if id == 0 {
		t.Fatal("no snapshot request on a stream")
	}
	h.videoStatus(true, true, 1920, 1080, 60, 0)
	if len(h.f.images) != 0 {
		t.Fatalf("a stream of the same size ended the snapshot: %+v", h.f.images)
	}
	h.videoStatus(true, true, 1280, 720, 30, 0)
	h.expectSnapshotFailed(id)
	h.feed(imageMsg(id, 0, 0, [8]uint16{1920, 1080, 0, 0, 1920, 1080, 1920, 1080}, []byte{1}))
	if len(h.f.images) != 1 || h.s.Counters.ServiceFaults != 0 || h.source() != SourceGuest {
		t.Fatalf("after the late answer: %d events, %d faults, source %v", len(h.f.images), h.s.Counters.ServiceFaults, h.source())
	}
}

// The user turns service video off: the open snapshot ends at once, and the
// image that the sender made before it got the news is ignored.
func TestSnapshotEndsWhenServiceVideoStops(t *testing.T) {
	h := videoOpen(t, settings1080p())
	h.videoFlags = 1 | 8
	h.registerVideo(3840, 2160, 60)
	h.s.DisplayStatus(true, true)
	h.expectVideoConfig(true, 1920, 1080, videoKbps1080p, 60)
	h.videoStatus(true, true, 1920, 1080, 30, 0)
	id, _ := h.s.SnapshotRequest(SnapshotParams{})
	if id == 0 {
		t.Fatal("no snapshot request on a stream")
	}
	settings := h.s.Settings()
	settings.VideoEnabled = false
	h.s.ApplySettings(settings)
	h.expectSnapshotFailed(id)
	h.feed(imageMsg(id, 0, 0, [8]uint16{1920, 1080, 0, 0, 1920, 1080, 1920, 1080}, []byte{1}))
	if len(h.f.images) != 1 || h.s.Counters.ServiceFaults != 0 {
		t.Fatalf("after the late answer: %d events, %d faults", len(h.f.images), h.s.Counters.ServiceFaults)
	}
}

// Each invalid video.image faults video, which fails the open snapshot; the
// session stays.
func TestSnapshotInvalidImages(t *testing.T) {
	full := [8]uint16{1920, 1080, 0, 0, 1920, 1080, 1280, 720}
	cases := []struct {
		name     string
		messages func(id uint32) []byte
	}{
		{"23 bytes", func(id uint32) []byte { return wireMsg(svcVideo, kVideoImage, le32(id), make([]byte, 19)) }},
		{"status 4", func(id uint32) []byte { return imageMsg(id, 4, 0, [8]uint16{}, nil) }},
		{"flag bit 2", func(id uint32) []byte { return imageMsg(id, 0, 4, full, []byte{1}) }},
		{"reserved byte", func(id uint32) []byte {
			return wireMsg(svcVideo, kVideoImage, le32(id), []byte{1, 0, 0, 1}, make([]byte, 16))
		}},
		{"Unavailable with data", func(id uint32) []byte { return imageMsg(id, 1, 0, [8]uint16{}, []byte{1}) }},
		{"Busy with more", func(id uint32) []byte { return imageMsg(id, 2, 1, [8]uint16{}, nil) }},
		{"Failed with a size", func(id uint32) []byte { return imageMsg(id, 3, 0, full, nil) }},
		{"area past the frame", func(id uint32) []byte {
			return imageMsg(id, 0, 0, [8]uint16{1920, 1080, 1900, 0, 100, 100, 100, 100}, []byte{1})
		}},
		{"area without a height", func(id uint32) []byte {
			return imageMsg(id, 0, 0, [8]uint16{1920, 1080, 0, 0, 100, 0, 100, 0}, []byte{1})
		}},
		{"image larger than the area", func(id uint32) []byte {
			return imageMsg(id, 0, 0, [8]uint16{1920, 1080, 0, 0, 640, 360, 641, 360}, []byte{1})
		}},
		{"another area than the request", func(id uint32) []byte {
			return imageMsg(id, 0, 0, [8]uint16{1920, 1080, 0, 0, 640, 360, 640, 360}, []byte{1})
		}},
		{"another size than the limits give", func(id uint32) []byte {
			return imageMsg(id, 0, 0, [8]uint16{1920, 1080, 0, 0, 1920, 1080, 1278, 719}, []byte{1})
		}},
		{"OK without an image", func(id uint32) []byte { return imageMsg(id, 0, 0, full, nil) }},
		{"messages differ in a size", func(id uint32) []byte {
			other := full
			other[7] = 700
			return cat(imageMsg(id, 0, 1, full, []byte{1}), imageMsg(id, 0, 0, other, []byte{2}))
		}},
		{"messages differ in the still bit", func(id uint32) []byte {
			return cat(imageMsg(id, 0, 1|2, full, []byte{1}), imageMsg(id, 0, 0, full, []byte{2}))
		}},
		{"snapshot from the sender", func(id uint32) []byte { return wireMsg(svcVideo, kVideoSnapshot, le32(id), make([]byte, 16)) }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := snapshotOpen(t)
			id, _ := h.s.SnapshotRequest(SnapshotParams{MaxWidth: 1280, MaxHeight: 720})
			h.expect(svcVideo, kVideoSnapshot)
			h.feed(c.messages(id))
			if !h.s.Open() || h.s.Counters.ServiceFaults != 1 || h.s.SnapshotAvailable() {
				t.Fatalf("open %v faults %d available %v", h.s.Open(), h.s.Counters.ServiceFaults, h.s.SnapshotAvailable())
			}
			h.expectSnapshotFailed(id)
			h.expectVideoConfig(false, 2560, 1440, videoKbps1440p, 60)
		})
	}
}

// --- Accessibility service ---

func windowRecord(flags, x, y, w, h uint16, application, title string) []byte {
	return cat([]byte{1, 0}, le16(flags), le16(x), le16(y), le16(w), le16(h),
		[]byte{byte(len(application))}, []byte(application), le16(uint16(len(title))), []byte(title))
}

func elementRecord(depth byte, flags, x, y, w, h uint16, role, name, value string) []byte {
	return cat([]byte{2, depth}, le16(flags), le16(x), le16(y), le16(w), le16(h),
		[]byte{byte(len(role))}, []byte(role), le16(uint16(len(name))), []byte(name), le16(uint16(len(value))), []byte(value))
}

func treeMsg(id uint32, status, flags byte, records ...[]byte) []byte {
	return wireMsg(svcA11y, kA11yTree, cat(le32(id), []byte{status, flags, 0, 0}), cat(records...))
}

// a11yOpen: an open session with the setting on and the service registered,
// nothing written since.
func a11yOpen(t *testing.T) *harness {
	t.Helper()
	settings := defaultSettings()
	settings.AccessibilityEnabled = true
	h := newHarness(t, hooksServices, settings)
	h.openSession()
	h.registerService(svcA11y, 1)
	// The KVM sends no answer to accessibility.capabilities.
	h.expectNone()
	return h
}

func (h *harness) expectTreeFailed(id uint32) {
	h.t.Helper()
	if len(h.f.trees) != 1 || h.f.trees[0].requestID != id || h.f.trees[0].tree.Answered ||
		h.f.trees[0].tree.Status != AccessibilityFailed {
		h.t.Fatalf("tree events %+v, want request %d failed", h.f.trees, id)
	}
}

func TestAccessibility(t *testing.T) {
	h := newHarness(t, hooksServices, defaultSettings())
	h.openSession()
	params := AccessibilityParams{KVMDisplay: true, MaxElements: 200, TimeLimitMS: 1200, PictureWidth: 1280, PictureHeight: 720}
	h.registerService(svcA11y, 1)
	// The setting is off.
	if id, status := h.s.AccessibilityRequest(params); id != 0 || status != AccessibilityUnsupported {
		t.Fatalf("with the setting off: %d %v", id, status)
	}
	settings := h.s.Settings()
	settings.AccessibilityEnabled = true
	h.s.ApplySettings(settings)
	h.expect(svcSession, kConfig)

	id, status := h.s.AccessibilityRequest(params)
	if id == 0 || status != AccessibilityOK {
		t.Fatalf("request: %d %v", id, status)
	}
	m := h.expect(svcA11y, kA11yGet)
	want := cat(le32(id), []byte{1, 0}, le16(200), le16(1200), le16(1280), le16(720), make([]byte, 8))
	if !bytes.Equal(m.payload, want) {
		t.Fatalf("accessibility.get % x, want % x", m.payload, want)
	}
	if other, status := h.s.AccessibilityRequest(params); other != 0 || status != AccessibilityBusy {
		t.Fatalf("a second request: %d %v", other, status)
	}

	// Two messages; the password element is a sibling of the next one.
	h.feed(treeMsg(id, 0, 1|2,
		windowRecord(1, 0, 25, 1280, 695, "Safari", "Sign in"),
		windowRecord(0, 0, 0, 100, 100, "Finder", ""),
		elementRecord(1, 1, 520, 300, 400, 32, "TextField", "Email", "a@b.c")))
	h.feed(treeMsg(id, 0, 2,
		elementRecord(2, 8, 520, 350, 18, 18, "CheckBox", "Remember me", ""),
		elementRecord(1, 16, 520, 400, 400, 32, "SecureTextField", "Password", ""),
		elementRecord(1, 2, 520, 450, 80, 32, "Button", "Sign in", "")))
	wantTree := AccessibilityTree{Status: AccessibilityOK, Answered: true, Truncated: true, Records: []AccessibilityRecord{
		{Window: true, Flags: 1, X: 0, Y: 25, Width: 1280, Height: 695, Application: "Safari", Title: "Sign in"},
		{Window: true, X: 0, Y: 0, Width: 100, Height: 100, Application: "Finder"},
		{Depth: 1, Flags: 1, X: 520, Y: 300, Width: 400, Height: 32, Role: "TextField", Name: "Email", Value: "a@b.c"},
		{Depth: 2, Flags: 8, X: 520, Y: 350, Width: 18, Height: 18, Role: "CheckBox", Name: "Remember me"},
		{Depth: 1, Flags: 16, X: 520, Y: 400, Width: 400, Height: 32, Role: "SecureTextField", Name: "Password"},
		{Depth: 1, Flags: 2, X: 520, Y: 450, Width: 80, Height: 32, Role: "Button", Name: "Sign in"},
	}}
	if len(h.f.trees) != 1 || h.f.trees[0].requestID != id || !reflect.DeepEqual(h.f.trees[0].tree, wantTree) ||
		h.s.Counters.ServiceFaults != 0 {
		t.Fatalf("trees %+v, faults %d", h.f.trees, h.s.Counters.ServiceFaults)
	}

	// An area, a status other than OK.
	params = AccessibilityParams{MaxElements: 4096, PictureWidth: 1280, PictureHeight: 720, X: 640, Y: 360, Width: 640, Height: 360}
	next, _ := h.s.AccessibilityRequest(params)
	m = h.expect(svcA11y, kA11yGet)
	want = cat(le32(next), []byte{0, 0}, le16(4096), le16(0), le16(1280), le16(720), le16(640), le16(360), le16(640), le16(360))
	if next == id || !bytes.Equal(m.payload, want) {
		t.Fatalf("accessibility.get % x, want % x", m.payload, want)
	}
	h.feed(treeMsg(next, 3, 0))
	if e := h.f.trees[1]; e.requestID != next || !e.tree.Answered || e.tree.Status != AccessibilityDenied || len(e.tree.Records) != 0 {
		t.Fatalf("Denied: %+v", e)
	}

	// Invalid parameters never reach the wire.
	for _, p := range []AccessibilityParams{
		{MaxElements: 0, PictureWidth: 1280, PictureHeight: 720},
		{MaxElements: 4097, PictureWidth: 1280, PictureHeight: 720},
		{MaxElements: 1, PictureWidth: 0, PictureHeight: 720},
		{MaxElements: 1, PictureWidth: 1280, PictureHeight: 720, X: 641, Width: 640, Height: 10},
		{MaxElements: 1, PictureWidth: 1280, PictureHeight: 720, X: 1, Y: 1},
	} {
		if id, status := h.s.AccessibilityRequest(p); id != 0 || status != AccessibilityFailed {
			t.Fatalf("%+v: %d %v", p, id, status)
		}
	}
	h.expectNone()
}

// An open request ends after 10 seconds, with the setting, the registration
// and the session; a cancelled one ends without a call. A late answer is
// ignored.
func TestAccessibilityRequestEnds(t *testing.T) {
	params := AccessibilityParams{MaxElements: 10, PictureWidth: 1280, PictureHeight: 720}
	t.Run("timeout", func(t *testing.T) {
		h := a11yOpen(t)
		id, _ := h.s.AccessibilityRequest(params)
		h.f.now += 10000 - 1
		h.tick()
		if len(h.f.trees) != 0 {
			t.Fatalf("abandoned before 10 s")
		}
		h.f.now++
		h.tick()
		h.expectTreeFailed(id)
		h.feed(treeMsg(id, 0, 0, windowRecord(0, 0, 0, 10, 10, "a", "b")))
		if len(h.f.trees) != 1 || h.s.Counters.ServiceFaults != 0 {
			t.Fatalf("late answer: %d events, %d faults", len(h.f.trees), h.s.Counters.ServiceFaults)
		}
	})
	t.Run("cancel", func(t *testing.T) {
		h := a11yOpen(t)
		id, _ := h.s.AccessibilityRequest(params)
		h.s.AccessibilityCancel(id)
		h.feed(treeMsg(id, 0, 0))
		h.f.now += 10000
		h.tick()
		if len(h.f.trees) != 0 || h.s.Counters.ServiceFaults != 0 {
			t.Fatalf("cancelled: %+v, %d faults", h.f.trees, h.s.Counters.ServiceFaults)
		}
		if next, status := h.s.AccessibilityRequest(params); next == 0 || status != AccessibilityOK {
			t.Fatalf("after the cancel: %d %v", next, status)
		}
	})
	t.Run("setting off", func(t *testing.T) {
		h := a11yOpen(t)
		id, _ := h.s.AccessibilityRequest(params)
		h.f.clearOutput()
		settings := h.s.Settings()
		settings.AccessibilityEnabled = false
		h.s.ApplySettings(settings)
		h.expectTreeFailed(id)
		if m := h.expect(svcSession, kConfig); !strings.Contains(string(m.payload), `"accessibility_enabled":false`) {
			t.Fatalf("session.config %s", m.payload)
		}
		if h.s.AccessibilityAvailable() {
			t.Fatalf("available with the setting off")
		}
	})
	t.Run("withdrawn", func(t *testing.T) {
		h := a11yOpen(t)
		id, _ := h.s.AccessibilityRequest(params)
		h.registerService(svcA11y, 0)
		h.expectTreeFailed(id)
	})
	t.Run("session ends", func(t *testing.T) {
		h := a11yOpen(t)
		id, _ := h.s.AccessibilityRequest(params)
		h.s.End("test")
		h.expectTreeFailed(id)
	})
}

// Each invalid message faults the accessibility service, which fails the open
// request; the session stays.
func TestAccessibilityInvalidTrees(t *testing.T) {
	// The area is 100,100 to 500,400; at most three elements.
	params := AccessibilityParams{MaxElements: 3, PictureWidth: 1280, PictureHeight: 720, X: 100, Y: 100, Width: 400, Height: 300}
	window := windowRecord(0, 100, 100, 400, 300, "App", "Title")
	element := func(depth byte, flags uint16) []byte {
		return elementRecord(depth, flags, 110, 110, 10, 10, "Button", "OK", "")
	}
	var windows [][]byte
	for range 65 {
		windows = append(windows, window)
	}
	cases := []struct {
		name     string
		messages func(id uint32) []byte
	}{
		{"7 bytes", func(id uint32) []byte { return wireMsg(svcA11y, kA11yTree, le32(id), []byte{0, 0, 0}) }},
		{"status 5", func(id uint32) []byte { return treeMsg(id, 5, 0) }},
		{"flag bit 2", func(id uint32) []byte { return treeMsg(id, 0, 4) }},
		{"reserved byte", func(id uint32) []byte { return wireMsg(svcA11y, kA11yTree, le32(id), []byte{0, 0, 1, 0}) }},
		{"Denied with a record", func(id uint32) []byte { return treeMsg(id, 3, 0, window) }},
		{"Busy with more", func(id uint32) []byte { return treeMsg(id, 2, 1) }},
		{"record cut short", func(id uint32) []byte { return treeMsg(id, 0, 0, window[:len(window)-1]) }},
		{"record kind 3", func(id uint32) []byte { return treeMsg(id, 0, 0, cat([]byte{3}, window[1:])) }},
		{"window after an element", func(id uint32) []byte { return treeMsg(id, 0, 0, element(1, 0), window) }},
		{"window at depth 1", func(id uint32) []byte { return treeMsg(id, 0, 0, cat([]byte{1, 1}, window[2:])) }},
		{"window flag bit 1", func(id uint32) []byte { return treeMsg(id, 0, 0, windowRecord(2, 100, 100, 10, 10, "a", "")) }},
		{"two focused windows", func(id uint32) []byte {
			focused := windowRecord(1, 100, 100, 10, 10, "a", "")
			return treeMsg(id, 0, 0, focused, focused)
		}},
		{"65 windows", func(id uint32) []byte { return treeMsg(id, 0, 0, windows...) }},
		{"element at depth 0", func(id uint32) []byte { return treeMsg(id, 0, 0, element(0, 0)) }},
		{"first element at depth 2", func(id uint32) []byte { return treeMsg(id, 0, 0, element(2, 0)) }},
		{"element two levels below the last", func(id uint32) []byte { return treeMsg(id, 0, 0, element(1, 0), element(3, 0)) }},
		{"element below a password element", func(id uint32) []byte { return treeMsg(id, 0, 0, element(1, 16), element(2, 0)) }},
		{"password element with a value", func(id uint32) []byte {
			return treeMsg(id, 0, 0, elementRecord(1, 16, 110, 110, 10, 10, "SecureTextField", "", "secret"))
		}},
		{"element flag bit 5", func(id uint32) []byte { return treeMsg(id, 0, 0, element(1, 32)) }},
		{"four elements for max_elements 3", func(id uint32) []byte {
			return treeMsg(id, 0, 0, element(1, 0), element(1, 0), element(1, 0), element(1, 0))
		}},
		{"record left of the area", func(id uint32) []byte { return treeMsg(id, 0, 0, windowRecord(0, 99, 100, 10, 10, "a", "")) }},
		{"record past the area", func(id uint32) []byte { return treeMsg(id, 0, 0, windowRecord(0, 400, 100, 101, 10, "a", "")) }},
		{"record of width 0", func(id uint32) []byte { return treeMsg(id, 0, 0, windowRecord(0, 100, 100, 0, 10, "a", "")) }},
		{"role of 65 bytes", func(id uint32) []byte {
			return treeMsg(id, 0, 0, elementRecord(1, 0, 110, 110, 10, 10, strings.Repeat("r", 65), "", ""))
		}},
		{"name of 257 bytes", func(id uint32) []byte {
			return treeMsg(id, 0, 0, elementRecord(1, 0, 110, 110, 10, 10, "Button", strings.Repeat("n", 257), ""))
		}},
		{"title not UTF-8", func(id uint32) []byte { return treeMsg(id, 0, 0, windowRecord(0, 100, 100, 10, 10, "a", "\xc0\x80")) }},
		{"text past the end", func(id uint32) []byte {
			return treeMsg(id, 0, 0, cat([]byte{1, 0}, le16(0), le16(100), le16(100), le16(10), le16(10), []byte{5, 'a'}))
		}},
		{"messages differ in the status", func(id uint32) []byte { return cat(treeMsg(id, 0, 1, window), treeMsg(id, 4, 0)) }},
		{"messages differ in the truncated bit", func(id uint32) []byte {
			return cat(treeMsg(id, 0, 1, window), treeMsg(id, 0, 2, element(1, 0)))
		}},
		{"get from the sender", func(id uint32) []byte { return wireMsg(svcA11y, kA11yGet, le32(id), make([]byte, 16)) }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := a11yOpen(t)
			id, _ := h.s.AccessibilityRequest(params)
			h.expect(svcA11y, kA11yGet)
			h.feed(c.messages(id))
			if !h.s.Open() || h.s.Counters.ServiceFaults != 1 || h.s.AccessibilityAvailable() {
				t.Fatalf("open %v faults %d available %v", h.s.Open(), h.s.Counters.ServiceFaults, h.s.AccessibilityAvailable())
			}
			h.expectTreeFailed(id)
			h.expectNone()
		})
	}
}
