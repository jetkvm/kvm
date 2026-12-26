package kvm

import (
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
	// DisplayRestore completed. presented: its EDID is on the target.
	owned     atomic.Bool
	presented atomic.Bool
	edid      atomic.Value // string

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
	v.edid.Store("")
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

func (s *osServicesService) DisplayPresent(width, height, serial uint32) bool {
	if !edid.Supported(int(width), int(height)) {
		return false
	}
	data, err := edid.Build(int(width), int(height), serial)
	if err != nil {
		return false
	}
	v := &s.video
	v.presented.Store(false)
	v.owned.Store(true)
	go vncScreenChanged()
	want := edid.Hex(data)
	v.edid.Store(want)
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
		// The host sees its display change, so a recording that holds the
		// pipeline before or by the end of the change is not of one display.
		// stopNativeVideo took videoPauseMu, so a recording that was being
		// started when this began has its lease by now; one that starts later
		// is refused because the display is owned. The second check covers a
		// restore, which is not refused.
		err := changeHostDisplayUnderRecording("os_services_present")
		if err != nil {
			osServicesLogger.Warn().Err(err).Msg("cannot present the KVM display")
			// An operation that came during the change has the display.
			if !v.edid.CompareAndSwap(want, "") {
				return
			}
			v.owned.Store(false)
			go vncScreenChanged()
			// The failed change can leave the target without a display.
			if err := reapplyHostDisplayAdvertisement("os_services_present_failed"); err != nil {
				osServicesLogger.Warn().Err(err).Msg("cannot restore the hardware capture's EDID")
			}
			return
		}
		if v.edid.Load() != want {
			return
		}
		osServicesLogger.Info().Uint32("width", width).Uint32("height", height).Msg("KVM display presented for service video")
		v.presented.Store(true)
	}
	return true
}

// changeHostDisplayUnderRecording changes the host display and records that it
// did so against any recording holding the pipeline. The change lowers HPD and
// waits, so a recording that ends during it must already be marked: the
// interruption is counted before the change for a recording that exists, and
// again after it for one that was acquired meanwhile (a restore is not refused
// the way a present is).
func changeHostDisplayUnderRecording(reason string) error {
	heldBefore := captureHoldsVideo()
	if heldBefore {
		captureInterruptions.Add(1)
	}
	err := changeHostDisplay(reason)
	if !heldBefore && captureHoldsVideo() {
		captureInterruptions.Add(1)
	}
	return err
}

func (s *osServicesService) DisplayRestore() {
	v := &s.video
	v.edid.Store("")
	v.ops <- func() {
		// A display was presented after this restore: that operation
		// changes the display, and the display stays owned.
		if v.edid.Load() != "" {
			return
		}
		err := changeHostDisplayUnderRecording("os_services_restore")
		if err != nil {
			osServicesLogger.Warn().Err(err).Msg("cannot restore the hardware capture's EDID")
		}
		// A present that came during the change has the display.
		if v.edid.Load() != "" {
			return
		}
		v.presented.Store(false)
		v.owned.Store(false)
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
				timinglog.Frame(timestamp, f.received)
			}
		}
		v.pool.Put(f.buf)
		v.s.link.Wake()
	}
}
