package kvm

import (
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jetkvm/kvm/internal/osservices"
	"github.com/jetkvm/kvm/internal/osservices/edid"
	"github.com/jetkvm/kvm/internal/timinglog"
	"github.com/pion/webrtc/v4"
)

const (
	// guestFrameCapacity is the largest access unit of service video.
	guestFrameCapacity = 4 * 1024 * 1024
	// guestFrameQueue frames wait for the WebRTC track at most; while it is
	// full, the session holds the USB read.
	guestFrameQueue = 8
	// hardwareCaptureRestartDelay: the hardware capture starts again this
	// long after the KVM display is gone. The target needs the time to set
	// its output for the hardware capture's EDID. A new switch in that time
	// cancels the start.
	hardwareCaptureRestartDelay = 2 * time.Second
	captureHold                 = time.Second
	videoSchedulePeriodMinUS    = 8000
	videoSchedulePeriodMaxUS    = 50000
)

type guestFrame struct {
	buf      *[]byte
	length   int
	pts90k   uint32
	keyframe bool
	codec    osservices.Codec
	fps      uint32
	// received: when the last byte of the access unit was there.
	received time.Time
}

// guestVideo shows service video: it presents the KVM display through the
// EDID, keeps the hardware capture off meanwhile, and writes the access
// units to the browser's video track.
type guestVideo struct {
	s *osServicesService

	// owned: service video owns the display, from DisplayPresent until
	// DisplayRestore completed. presented: its EDID is on the target. edid is
	// the EDID of the newest DisplayPresent, a pointer of its own for each
	// one, or nil after a DisplayRestore. displayMu guards their changes.
	displayMu sync.Mutex
	owned     atomic.Bool
	presented atomic.Bool
	edid      atomic.Pointer[string]

	// Display changes run in order on one goroutine, outside the session
	// lock. restartGeneration, of that goroutine, cancels a pending start
	// of the hardware capture.
	ops               chan func()
	restartGeneration uint64

	captureUntil time.Time

	frames   chan guestFrame
	reserved atomic.Int32
	slot     *[]byte
	pool     sync.Pool

	// The browser's keyframe request: a generation the session takes, and
	// whether delta frames wait for a keyframe.
	keyMu        sync.Mutex
	keyframeGen  uint32
	nextGen      uint32
	needKeyframe atomic.Bool
}

func (v *guestVideo) init(s *osServicesService) {
	v.s = s
	v.ops = make(chan func(), 32)
	v.frames = make(chan guestFrame, guestFrameQueue)
	v.pool.New = func() any {
		b := make([]byte, 0, 256*1024)
		return &b
	}
	go func() {
		for op := range v.ops {
			op()
		}
	}()
	go v.writer()
}

// tick reports the KVM display to the session; called with the session lock
// held.
func (v *guestVideo) tick(session *osservices.Session) {
	session.DisplayStatus(v.presented.Load(), v.owned.Load())
	session.DisplayHeld(false)
	// Lost packets that are not sent again leave the picture broken until a
	// keyframe, and the browser asks for one late.
	if browser := currentSession; browser != nil && browser.VideoTrack != nil && browser.videoSender.Overrun() {
		browser.videoFeedback.overrun.Store(true)
		v.wantKeyframe()
	}
}

func (v *guestVideo) wantKeyframe() {
	v.keyMu.Lock()
	defer v.keyMu.Unlock()
	v.needKeyframe.Store(true)
	if v.keyframeGen == 0 {
		v.nextGen++
		if v.nextGen == 0 {
			v.nextGen = 1
		}
		v.keyframeGen = v.nextGen
	}
}

// --- VideoPlatform (called with the session lock held) ---------------------------

func (s *osServicesService) DisplayPresent(width, height, serial uint32, fast bool) bool {
	if !edid.Supported(int(width), int(height)) {
		return false
	}
	data, err := edid.Build(int(width), int(height), serial, fast)
	if err != nil {
		return false
	}
	v := &s.video
	hex := edid.Hex(data)
	want := &hex
	v.displayMu.Lock()
	v.presented.Store(false)
	v.owned.Store(true)
	v.edid.Store(want)
	v.displayMu.Unlock()
	go vncScreenChanged()
	v.ops <- func() {
		// A restore or another display came after this one: that
		// operation changes the display.
		if v.edid.Load() != want {
			return
		}
		v.restartGeneration++
		// The hardware capture is off before the display changes, so that
		// it does not follow the target to the mode of the KVM display.
		// The stop does nothing when no capture runs.
		stopNativeVideo()
		if err := changeHostDisplay("os_services_present"); err != nil {
			osServicesLogger.Warn().Err(err).Msg("cannot present the KVM display")
			if !v.displayChanged(want, false) {
				return
			}
			go vncScreenChanged()
			// The failed change can leave the target without a display.
			if err := reapplyHostDisplayAdvertisement("os_services_present_failed"); err != nil {
				osServicesLogger.Warn().Err(err).Msg("cannot restore the hardware capture's EDID")
			}
			return
		}
		if v.displayChanged(want, true) {
			osServicesLogger.Info().Uint32("width", width).Uint32("height", height).Bool("fast", fast).Msg("KVM display presented for service video")
		}
	}
	return true
}

// displayChanged ends the display change for the EDID want, which leaves the
// KVM display on the target or not. It returns false, and changes nothing, when
// a request that came during the change has the display.
func (v *guestVideo) displayChanged(want *string, presented bool) bool {
	v.displayMu.Lock()
	defer v.displayMu.Unlock()
	if v.edid.Load() != want {
		return false
	}
	v.presented.Store(presented)
	if !presented {
		v.owned.Store(false)
		v.edid.Store(nil)
	}
	return true
}

func (s *osServicesService) DisplayRestore() {
	v := &s.video
	v.displayMu.Lock()
	v.edid.Store(nil)
	v.displayMu.Unlock()
	v.ops <- func() {
		// A display was presented after this restore: that operation
		// changes the display, and the display stays owned.
		if v.edid.Load() != nil {
			return
		}
		if err := changeHostDisplay("os_services_restore"); err != nil {
			osServicesLogger.Warn().Err(err).Msg("cannot restore the hardware capture's EDID")
		}
		if !v.displayChanged(nil, false) {
			return
		}
		go vncScreenChanged()
		osServicesLogger.Info().Msg("hardware capture restored")
		v.restartGeneration++
		generation := v.restartGeneration
		time.AfterFunc(hardwareCaptureRestartDelay, func() {
			v.ops <- func() {
				if v.restartGeneration != generation || v.owned.Load() {
					return
				}
				if session := currentSession; session != nil && getActiveSessions() > 0 {
					startNativeVideoForSession(session)
				} else {
					videoPauseMu.Lock()
					if vncVideoHeld.Load() {
						startVNCVideoLocked()
					}
					videoPauseMu.Unlock()
				}
			}
		})
	}
}

func (s *osServicesService) VideoStream(width, height, fps uint32, codec osservices.Codec) int {
	osServicesLogger.Info().Uint32("width", width).Uint32("height", height).Uint32("fps", fps).
		Str("codec", codec.String()).Msg("service video stream")
	return guestFrameCapacity
}

func (v *guestVideo) holdCapture() {
	v.captureUntil = time.Now().Add(captureHold)
}

func (s *osServicesService) VideoWanted() bool {
	if videoViewers.Load() > 0 {
		s.video.holdCapture()
	}
	return time.Now().Before(s.video.captureUntil)
}

func (s *osServicesService) VideoStopped() {
	s.video.wantKeyframe()
}

func (s *osServicesService) FrameReserve(length int) ([]byte, bool) {
	v := &s.video
	session := currentSession
	if session == nil || session.VideoTrack == nil {
		return nil, false
	}
	if int(v.reserved.Load())+len(v.frames) >= guestFrameQueue {
		return nil, true
	}
	buf := v.pool.Get().(*[]byte)
	if cap(*buf) < length {
		b := make([]byte, length)
		buf = &b
	}
	*buf = (*buf)[:length]
	v.reserved.Add(1)
	v.slot = buf
	return *buf, false
}

func (s *osServicesService) FrameCommit(frame *osservices.VideoFrame) bool {
	v := &s.video
	buf := v.slot
	v.slot = nil
	v.reserved.Add(-1)
	if buf == nil {
		return false
	}
	select {
	case v.frames <- guestFrame{
		buf:      buf,
		length:   len(frame.Data),
		pts90k:   frame.PTS90k,
		keyframe: frame.Keyframe,
		codec:    frame.Codec,
		fps:      frame.FPS,
		received: s.start.Add(time.Duration(frame.ReceivedUS) * time.Microsecond),
	}:
		return true
	default:
		v.pool.Put(buf)
		return false
	}
}

func (s *osServicesService) FrameCancel(int) {
	v := &s.video
	if v.slot != nil {
		v.pool.Put(v.slot)
		v.slot = nil
		v.reserved.Add(-1)
	}
}

func (s *osServicesService) VideoGap() { s.video.wantKeyframe() }

func (s *osServicesService) KeyframeWanted() uint32 {
	v := &s.video
	// Without a browser, no frame answers the request. The request stays
	// for the next browser.
	if session := currentSession; session == nil || session.VideoTrack == nil {
		return 0
	}
	v.keyMu.Lock()
	defer v.keyMu.Unlock()
	return v.keyframeGen
}

func (s *osServicesService) KeyframeDone(generation uint32, delivered bool) {
	v := &s.video
	v.keyMu.Lock()
	defer v.keyMu.Unlock()
	if delivered && generation == v.keyframeGen {
		v.keyframeGen = 0
	}
}

// VideoNetwork reports the route to the browser. Without a browser the stream
// keeps its static targets.
func (s *osServicesService) VideoNetwork(ceilingKbps uint32) osservices.VideoNetwork {
	session := currentSession
	if session == nil || session.VideoTrack == nil {
		return osservices.VideoNetwork{}
	}
	return session.videoFeedback.step(ceilingKbps * 1000)
}

// rpcSetVideoSchedule: the browser steers when the sender captures, so that the
// pictures arrive right after a refresh of its screen. A browser that another
// one replaced steers no more.
func rpcSetVideoSchedule(browser *Session, periodUS uint32, shiftUS int32) error {
	s, err := requireOSServices()
	if err != nil {
		return err
	}
	if periodUS != 0 && (periodUS < videoSchedulePeriodMinUS || periodUS > videoSchedulePeriodMaxUS) ||
		int64(shiftUS) > int64(periodUS) || int64(shiftUS) < -int64(periodUS) {
		return errors.New("invalid video schedule")
	}
	return browser.input(func() error {
		s.do(func(session *osservices.Session) { session.VideoSchedule(periodUS, shiftUS) })
		return nil
	})
}

// osServicesBrowserTookOver: next is the current session, and the session of
// before accepts no input.
func osServicesBrowserTookOver(next *Session) {
	if osServices == nil {
		return
	}
	osServices.do(func(session *osservices.Session) {
		session.VideoSchedule(0, 0)
		// The source can have changed since next chose its playout delay.
		if session.Source() == osservices.SourcePhysical {
			next.restorePlayoutDelay()
		}
	})
}

// restorePlayoutDelay gives the video the delay that the browser asked for,
// which the video of the hardware capture needs.
func (s *Session) restorePlayoutDelay() {
	if s != nil && s.videoPlayout != nil {
		s.videoPlayout.SetVideoMax(s.videoPlayoutMax10ms)
	}
}

// osServicesSchedulesVideo: the browser gets service video that follows its
// schedule, now or once the sender's video starts.
func osServicesSchedulesVideo() bool {
	if osServices == nil || !osServices.config().VideoEnabled {
		return false
	}
	var st osservices.State
	source := osservices.SourcePhysical
	osServices.do(func(session *osservices.Session) { st, source = session.State(), session.Source() })
	return source != osservices.SourcePhysical && st.VideoRegistered && st.VideoCodecFlags&osservices.VideoFlagSchedule != 0
}

// writer writes the access units to the browser's video track. Until a
// keyframe arrives, delta frames do not go to the browser.
func (v *guestVideo) writer() {
	var lastPTS uint32
	havePTS := false
	// pts is the capture time on a clock that only moves forward, made from
	// the steps between the frames that went to the browser.
	var pts time.Duration
	for f := range v.frames {
		session := currentSession
		data := (*f.buf)[:f.length]
		wantCodec := osservices.CodecH264
		if session != nil && session.codecMimeType == webrtc.MimeTypeH265 {
			wantCodec = osservices.CodecH265
		}
		switch {
		case session == nil || session.VideoTrack == nil || f.codec != wantCodec || !v.owned.Load():
		case !f.keyframe && v.needKeyframe.Load():
		default:
			if f.keyframe {
				v.needKeyframe.Store(false)
			}
			step := time.Second / time.Duration(max(f.fps, 1))
			if havePTS {
				delta := time.Duration(f.pts90k-lastPTS) * time.Second / 90000
				if delta > 0 && delta <= time.Second {
					step = delta
				}
			}
			lastPTS = f.pts90k
			havePTS = true
			pts += step
			// The timing log has the frame when the track sent packets
			// for it.
			timestamp, sent, err := session.writeVideoFrame(videoClockService, data, pts)
			if err != nil {
				osServicesLogger.Debug().Err(err).Msg("cannot write service video")
			} else if sent {
				session.videoFeedback.sentBytes.Add(uint64(len(data)))
				timinglog.Frame(timestamp, f.received)
			}
		}
		v.pool.Put(f.buf)
		v.s.link.Wake()
	}
}
