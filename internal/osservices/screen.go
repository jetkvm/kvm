package osservices

import "bytes"

// takeID returns the next ID of a counter, never 0.
func takeID(next *uint32) uint32 {
	*next++
	if *next == 0 {
		*next = 1
	}
	return *next
}

// areaValid: four zeros, or a width and a height that are not zero.
func areaValid(x, y, width, height uint16) bool {
	return x|y|width|height == 0 || (width != 0 && height != 0)
}

// --- Video snapshots --------------------------------------------------------

// SnapshotParams is a video.snapshot: an area of the frame (four zeros: the
// whole frame), the largest image (zero: no limit) and how long the sender
// waits for a still picture.
type SnapshotParams struct {
	X, Y, Width, Height uint16
	MaxWidth, MaxHeight uint16
	SettleMS            uint16
}

// SnapshotImage is the answer to a video.snapshot.
type SnapshotImage struct {
	Status SnapshotStatus
	// Answered: the sender answered. Otherwise the KVM stopped waiting, and
	// Status is Failed.
	Answered bool
	// Still: the picture did not change during the last 100 ms of the wait.
	Still                   bool
	FrameWidth, FrameHeight uint16
	// The area of the frame that the image shows.
	X, Y, Width, Height     uint16
	ImageWidth, ImageHeight uint16
	JPEG                    []byte
}

type snapshotRequest struct {
	id         uint32
	deadlineMS int64
	params     SnapshotParams
	// The first video.image's fields before data, without the more bit.
	head  []byte
	image []byte
}

// SnapshotAvailable: the sender answers video.snapshot, and the platform
// takes the answers.
func (s *Session) SnapshotAvailable() bool {
	return s.link == linkOpen && s.videoRegistered && s.videoCodecFlags&videoFlagSnapshot != 0 && s.snapshots != nil
}

// SnapshotRetry lets a screenshot request the same recovery as a viewer
// when HDMI took over after an idle stop timed out.
func (s *Session) SnapshotRetry() bool {
	return s.videoIdleRetry != idleNoRetry && s.SnapshotAvailable()
}

// SnapshotRequest sends video.snapshot. It returns the request ID, or 0 and
// why no request went out: Unavailable without a sender that answers, Busy
// while a snapshot is open, Failed for an invalid area or a failed write.
// SnapshotDone follows each request that went out, unless it is cancelled.
func (s *Session) SnapshotRequest(p SnapshotParams) (uint32, SnapshotStatus) {
	if !s.SnapshotAvailable() {
		return 0, SnapshotUnavailable
	}
	if s.snapshot.id != 0 {
		return 0, SnapshotBusy
	}
	if !areaValid(p.X, p.Y, p.Width, p.Height) {
		return 0, SnapshotFailed
	}
	id := takeID(&s.nextSnapshotID)
	payload := le.AppendUint32(make([]byte, 0, videoSnapshotLen), id)
	for _, v := range []uint16{p.X, p.Y, p.Width, p.Height, p.MaxWidth, p.MaxHeight, p.SettleMS, 0} {
		payload = le.AppendUint16(payload, v)
	}
	if !s.sendMessage(ServiceVideo, videoSnapshot, payload) {
		return 0, SnapshotFailed
	}
	s.snapshot = snapshotRequest{id: id, deadlineMS: s.nowMS() + int64(p.SettleMS) + SnapshotTimeoutMS, params: p}
	return id, SnapshotOK
}

// SnapshotCancel: the platform stops waiting for a snapshot. No SnapshotDone
// follows, and a late answer is ignored.
func (s *Session) SnapshotCancel(id uint32) {
	if id != 0 && s.snapshot.id == id {
		s.snapshot = snapshotRequest{}
	}
}

func (s *Session) finishSnapshot(image SnapshotImage) {
	id := s.snapshot.id
	s.snapshot = snapshotRequest{}
	s.snapshots.SnapshotDone(id, image)
}

// failSnapshot: the KVM stops waiting for the open snapshot.
func (s *Session) failSnapshot() {
	if s.snapshot.id != 0 {
		s.finishSnapshot(SnapshotImage{Status: SnapshotFailed})
	}
}

// imageHeadError tells why the fields of a video.image before data break the
// rules, or "".
func imageHeadError(p []byte) string {
	if len(p) < videoImageHeaderLen || p[4] > byte(SnapshotFailed) || p[5]&^(imageMore|imageStill) != 0 || p[6]|p[7] != 0 {
		return "invalid video.image"
	}
	if SnapshotStatus(p[4]) != SnapshotOK {
		// One message without data, and zeros after reserved.
		if len(p) != videoImageHeaderLen || p[5]&imageMore != 0 || le.Uint64(p[8:])|le.Uint64(p[16:]) != 0 {
			return "a video.image with a status other than OK and an image"
		}
		return ""
	}
	field := func(offset int) uint32 { return uint32(le.Uint16(p[offset:])) }
	frameWidth, frameHeight := field(8), field(10)
	x, y, width, height := field(12), field(14), field(16), field(18)
	imageWidth, imageHeight := field(20), field(22)
	if width == 0 || height == 0 || x+width > frameWidth || y+height > frameHeight ||
		imageWidth == 0 || imageHeight == 0 || imageWidth > width || imageHeight > height {
		return "a video.image with an invalid size"
	}
	return ""
}

// SnapshotImageSize is the size of the image of a width x height area that
// the sender makes for the limits maxWidth and maxHeight (zero: no limit):
// the area, or smaller with the same proportions.
func SnapshotImageSize(width, height, maxWidth, maxHeight int) (int, int) {
	limit := func(side, max int) int {
		if max != 0 && max < side {
			return max
		}
		return side
	}
	w, h := limit(width, maxWidth), limit(height, maxHeight)
	if w*height <= h*width {
		return w, max(height*w/width, 1)
	}
	return max(width*h/height, 1), h
}

// answerError tells why the fields of an OK video.image before data do not
// answer the request, or "": the area is the one asked for, and the image
// has the size that the limits give.
func (p *SnapshotParams) answerError(head []byte) string {
	field := func(offset int) uint16 { return le.Uint16(head[offset:]) }
	if SnapshotStatus(head[4]) != SnapshotOK {
		return ""
	}
	x, y, width, height := p.X, p.Y, p.Width, p.Height
	if width == 0 {
		x, y, width, height = 0, 0, field(8), field(10)
	}
	if field(12) != x || field(14) != y || field(16) != width || field(18) != height {
		return "a video.image of another area"
	}
	imageWidth, imageHeight := SnapshotImageSize(int(width), int(height), int(p.MaxWidth), int(p.MaxHeight))
	if int(field(20)) != imageWidth || int(field(22)) != imageHeight {
		return "a video.image of another size"
	}
	return ""
}

func (s *Session) handleVideoImage(payload []byte) {
	if !s.videoRegistered {
		return
	}
	if reason := imageHeadError(payload); reason != "" {
		s.faultService(ServiceVideo, reason)
		return
	}
	r := &s.snapshot
	if r.id == 0 || le.Uint32(payload) != r.id {
		return // abandoned; a late answer is ignored
	}
	head := append([]byte(nil), payload[:videoImageHeaderLen]...)
	head[5] &^= imageMore
	field := func(offset int) uint16 { return le.Uint16(head[offset:]) }
	switch {
	case r.head == nil:
		if reason := r.params.answerError(head); reason != "" {
			s.faultService(ServiceVideo, reason)
			return
		}
		r.head = head
	case !bytes.Equal(head, r.head):
		s.faultService(ServiceVideo, "the video.image messages of one answer differ")
		return
	}
	if len(r.image)+len(payload)-videoImageHeaderLen > snapshotImageMax {
		s.failSnapshot()
		return
	}
	r.image = append(r.image, payload[videoImageHeaderLen:]...)
	if payload[5]&imageMore != 0 {
		return
	}
	if head[4] == byte(SnapshotOK) && len(r.image) == 0 {
		s.faultService(ServiceVideo, "a video.image without an image")
		return
	}
	s.finishSnapshot(SnapshotImage{
		Status:      SnapshotStatus(head[4]),
		Answered:    true,
		Still:       head[5]&imageStill != 0,
		FrameWidth:  field(8),
		FrameHeight: field(10),
		X:           field(12),
		Y:           field(14),
		Width:       field(16),
		Height:      field(18),
		ImageWidth:  field(20),
		ImageHeight: field(22),
		JPEG:        r.image,
	})
}

// --- Accessibility service --------------------------------------------------

// AccessibilityParams is an accessibility.get: the picture of the display
// that the KVM works with, an area of it (four zeros: all of it), the most
// element records, the longest time for the read (zero: the sender's limit),
// and whether the KVM shows its hardware capture.
type AccessibilityParams struct {
	KVMDisplay                  bool
	MaxElements                 uint16
	TimeLimitMS                 uint16
	PictureWidth, PictureHeight uint16
	X, Y, Width, Height         uint16
}

// AccessibilityRecord is a window or an element, in pixels of the picture.
type AccessibilityRecord struct {
	Window bool
	// Depth: 0 for a window, 1 for an element directly in the window.
	Depth               uint8
	Flags               uint16
	X, Y, Width, Height uint16
	// A window has Application and Title, an element Role, Name and Value.
	Application, Title string
	Role, Name, Value  string
}

// AccessibilityTree is the answer to an accessibility.get.
type AccessibilityTree struct {
	Status AccessibilityStatus
	// Answered: the sender answered. Otherwise the KVM stopped waiting, and
	// Status is Failed.
	Answered bool
	// Truncated: the sender left out elements.
	Truncated bool
	// The windows from front to back, then the elements of the focused
	// window, each parent before its children.
	Records []AccessibilityRecord
}

type treeRequest struct {
	id         uint32
	deadlineMS int64
	params     AccessibilityParams
	started    bool
	tree       AccessibilityTree
	elements   int
	focused    bool
	// The last element: the next one is at most one level below it, and
	// not below a secret.
	lastDepth  int
	lastSecret bool
}

// AccessibilityAvailable: a sender that reads the display is connected, the
// setting is on and the platform takes the answers.
func (s *Session) AccessibilityAvailable() bool {
	return s.link == linkOpen && s.accessibilityRegistered && s.settings.AccessibilityEnabled && s.reader != nil
}

// AccessibilityRequest sends accessibility.get. It returns the request ID, or
// 0 and why no request went out: Unsupported without a sender that reads the
// display, Busy while a request is open, Failed for invalid parameters or a
// failed write. AccessibilityDone follows each request that went out, unless
// it is cancelled.
func (s *Session) AccessibilityRequest(p AccessibilityParams) (uint32, AccessibilityStatus) {
	if !s.AccessibilityAvailable() {
		return 0, AccessibilityUnsupported
	}
	if s.accessibility.id != 0 {
		return 0, AccessibilityBusy
	}
	if p.MaxElements == 0 || p.MaxElements > AccessibilityElementsMax || p.PictureWidth == 0 || p.PictureHeight == 0 ||
		!areaValid(p.X, p.Y, p.Width, p.Height) ||
		uint32(p.X)+uint32(p.Width) > uint32(p.PictureWidth) || uint32(p.Y)+uint32(p.Height) > uint32(p.PictureHeight) {
		return 0, AccessibilityFailed
	}
	id := takeID(&s.nextAccessibilityID)
	flags := byte(0)
	if p.KVMDisplay {
		flags = accessibilityKVMDisplay
	}
	payload := append(le.AppendUint32(make([]byte, 0, accessibilityGetLen), id), flags, 0)
	for _, v := range []uint16{p.MaxElements, p.TimeLimitMS, p.PictureWidth, p.PictureHeight, p.X, p.Y, p.Width, p.Height} {
		payload = le.AppendUint16(payload, v)
	}
	if !s.sendMessage(ServiceAccessibility, accessibilityGet, payload) {
		return 0, AccessibilityFailed
	}
	s.accessibility = treeRequest{id: id, deadlineMS: s.nowMS() + accessibilityTimeoutMS, params: p}
	return id, AccessibilityOK
}

// AccessibilityCancel: the platform stops waiting for a request. No
// AccessibilityDone follows, and a late answer is ignored.
func (s *Session) AccessibilityCancel(id uint32) {
	if id != 0 && s.accessibility.id == id {
		s.accessibility = treeRequest{}
	}
}

func (s *Session) finishAccessibility(tree AccessibilityTree) {
	id := s.accessibility.id
	s.accessibility = treeRequest{}
	s.reader.AccessibilityDone(id, tree)
}

// failAccessibility: the KVM stops waiting for the open request.
func (s *Session) failAccessibility() {
	if s.accessibility.id != 0 {
		s.finishAccessibility(AccessibilityTree{Status: AccessibilityFailed})
	}
}

// takeText takes a text from p: its length in size bytes (1 or 2), then at
// most limit bytes of UTF-8.
func takeText(p []byte, size, limit int) (string, []byte, bool) {
	if len(p) < size {
		return "", p, false
	}
	n := int(p[0])
	if size == 2 {
		n = int(le.Uint16(p))
	}
	p = p[size:]
	if n > limit || n > len(p) || !UTF8Valid(p[:n]) {
		return "", p, false
	}
	return string(p[:n]), p[n:], true
}

// addRecords checks and keeps the records of one accessibility.tree. It
// tells why they break the rules, or "".
func (r *treeRequest) addRecords(p []byte) string {
	q := &r.params
	left, top, width, height := uint32(q.X), uint32(q.Y), uint32(q.Width), uint32(q.Height)
	if width == 0 {
		width, height = uint32(q.PictureWidth), uint32(q.PictureHeight)
	}
	for len(p) > 0 {
		if len(p) < recordFixedLen {
			return "an accessibility.tree record cut short"
		}
		rec := AccessibilityRecord{
			Window: p[0] == recordWindow,
			Depth:  p[1],
			Flags:  le.Uint16(p[2:]),
			X:      le.Uint16(p[4:]),
			Y:      le.Uint16(p[6:]),
			Width:  le.Uint16(p[8:]),
			Height: le.Uint16(p[10:]),
		}
		kind := p[0]
		p = p[recordFixedLen:]
		x, y, w, h := uint32(rec.X), uint32(rec.Y), uint32(rec.Width), uint32(rec.Height)
		if w == 0 || h == 0 || x < left || y < top || x+w > left+width || y+h > top+height {
			return "an accessibility.tree record outside the area"
		}
		ok := false
		switch kind {
		case recordWindow:
			// Windows come first.
			focused := rec.Flags&AccessibilityFocused != 0
			if rec.Depth != 0 || rec.Flags&^AccessibilityFocused != 0 || r.elements != 0 ||
				len(r.tree.Records) >= accessibilityWindowsMax || (focused && r.focused) {
				return "an invalid window record"
			}
			r.focused = r.focused || focused
			rec.Application, p, ok = takeText(p, 1, recordShortTextMax)
			if ok {
				rec.Title, p, ok = takeText(p, 2, recordTextMax)
			}
		case recordElement:
			limit := r.lastDepth + 1
			if r.lastSecret {
				limit = r.lastDepth
			}
			const known = AccessibilityFocused | AccessibilityDisabled | AccessibilitySelected | AccessibilityChecked |
				AccessibilityPassword
			if rec.Depth == 0 || int(rec.Depth) > limit || rec.Flags&^known != 0 || r.elements >= int(q.MaxElements) {
				return "an invalid element record"
			}
			r.elements++
			r.lastDepth = int(rec.Depth)
			r.lastSecret = rec.Flags&AccessibilityPassword != 0
			rec.Role, p, ok = takeText(p, 1, recordShortTextMax)
			if ok {
				rec.Name, p, ok = takeText(p, 2, recordTextMax)
			}
			if ok {
				rec.Value, p, ok = takeText(p, 2, recordTextMax)
			}
			if ok && r.lastSecret && rec.Value != "" {
				return "a password element with a value"
			}
		default:
			return "an accessibility.tree record of an unknown kind"
		}
		if !ok {
			return "an invalid text in an accessibility.tree record"
		}
		r.tree.Records = append(r.tree.Records, rec)
	}
	return ""
}

func (s *Session) handleAccessibilityTree(payload []byte) {
	length := len(payload)
	if length < accessibilityTreeHeaderLen || payload[4] > byte(AccessibilityFailed) ||
		payload[5]&^(accessibilityMore|accessibilityTruncated) != 0 || payload[6]|payload[7] != 0 ||
		(payload[4] != byte(AccessibilityOK) && (length != accessibilityTreeHeaderLen || payload[5]&accessibilityMore != 0)) {
		s.faultService(ServiceAccessibility, "invalid accessibility.tree")
		return
	}
	r := &s.accessibility
	if r.id == 0 || le.Uint32(payload) != r.id {
		return // abandoned or cancelled; a late answer is ignored
	}
	status := AccessibilityStatus(payload[4])
	truncated := payload[5]&accessibilityTruncated != 0
	if r.started && (status != r.tree.Status || truncated != r.tree.Truncated) {
		s.faultService(ServiceAccessibility, "the accessibility.tree messages of one answer differ")
		return
	}
	r.started = true
	r.tree.Status = status
	r.tree.Truncated = truncated
	if reason := r.addRecords(payload[accessibilityTreeHeaderLen:]); reason != "" {
		s.faultService(ServiceAccessibility, reason)
		return
	}
	if payload[5]&accessibilityMore == 0 {
		tree := r.tree
		tree.Answered = true
		s.finishAccessibility(tree)
	}
}

func (s *Session) handleAccessibility(payload []byte) {
	switch s.kind {
	case accessibilityCapabilities:
		if s.parseFlagCapabilities(ServiceAccessibility, payload, accessibilityFlagTree, &s.accessibilityRegistered) &&
			!s.accessibilityRegistered {
			s.failAccessibility()
		}
	case accessibilityTree:
		s.handleAccessibilityTree(payload)
	case accessibilityGet:
		s.faultService(ServiceAccessibility, "a KVM-to-sender accessibility message from the sender")
	default:
		s.Counters.MessagesSkipped++
	}
}
