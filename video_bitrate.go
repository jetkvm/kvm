package kvm

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/jetkvm/kvm/internal/adaptivebitrate"
	"github.com/jetkvm/kvm/internal/logging"
	"github.com/pion/rtcp"
)

const (
	videoQualityAuto     = 0
	videoBitrateInterval = 250 * time.Millisecond
)

var (
	bitrateLogger     = logging.GetSubsystemLogger("bitrate")
	videoBitrateEpoch = time.Now()
	videoBitrateNow   = func() int64 { return time.Since(videoBitrateEpoch).Milliseconds() }
	videoBitrateLimit uint32
)

type videoFeedback struct {
	mu         sync.Mutex
	controller adaptivebitrate.Controller
	ssrc       uint32
	sentBytes  atomic.Uint64
	stalls     atomic.Uint64
}

func encoderQualityFactor(factor float64) float64 {
	if factor == videoQualityAuto {
		return 1
	}
	return factor
}

func (f *videoFeedback) handle(packet rtcp.Packet) {
	switch p := packet.(type) {
	case *rtcp.ReceiverEstimatedMaximumBitrate:
		f.mu.Lock()
		defer f.mu.Unlock()
		if len(p.SSRCs) > 0 && !containsSSRC(p.SSRCs, f.ssrc) {
			return
		}
		f.controller.Remb(uint32(min(p.Bitrate, float32(^uint32(0)))), videoBitrateNow())
	case *rtcp.ReceiverReport:
		f.mu.Lock()
		defer f.mu.Unlock()
		for _, report := range p.Reports {
			if report.SSRC == f.ssrc {
				f.controller.Loss(int32(report.TotalLost<<8)>>8, report.LastSequenceNumber)
			}
		}
	}
}

func containsSSRC(ssrcs []uint32, ssrc uint32) bool {
	for _, s := range ssrcs {
		if s == ssrc {
			return true
		}
	}
	return false
}

func (f *videoFeedback) reset() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.controller = adaptivebitrate.Controller{}
}

func (f *videoFeedback) step(ceilingBPS uint32) (uint32, adaptivebitrate.State) {
	f.mu.Lock()
	defer f.mu.Unlock()
	target := f.controller.Step(ceilingBPS, f.sentBytes.Load(), f.stalls.Load(), 0, videoBitrateNow())
	return target, f.controller.State()
}

func setVideoBitrateLimit(kbps uint32) (uint32, bool) {
	rate, err := nativeInstance.VideoSetBitrateLimit(kbps)
	if err != nil {
		bitrateLogger.Warn().Err(err).Uint32("kbps", kbps).Msg("failed to set the video bitrate limit")
		return 0, false
	}
	videoBitrateLimit = kbps
	return rate.CeilingKbps, true
}

func runVideoBitrate() {
	ticker := time.NewTicker(videoBitrateInterval)
	defer ticker.Stop()
	for range ticker.C {
		stepVideoBitrate()
	}
}

func stepVideoBitrate() {
	session := activeSession()
	if session == nil || session.VideoTrack == nil || config.VideoQualityFactor != videoQualityAuto || osServicesOwnsVideo() {
		if session != nil {
			session.videoFeedback.reset()
		}
		if videoBitrateLimit != 0 {
			setVideoBitrateLimit(0)
		}
		return
	}
	ceiling, ok := setVideoBitrateLimit(videoBitrateLimit)
	if !ok {
		return
	}
	if ceiling == 0 {
		session.videoFeedback.reset()
		return
	}
	target, state := session.videoFeedback.step(ceiling * 1000)
	bitrateLogger.Trace().
		Int64("stepMs", state.StepMS).
		Uint32("ceiling", state.Ceiling).
		Uint32("target", state.Target).
		Uint64("stepBytes", state.StepBytes).
		Uint64("stepStalls", state.StepStalls).
		Uint32("stepRemb", state.StepRemb).
		Uint32("stepReports", state.StepReports).
		Uint32("stepDecreases", state.StepDecreases).
		Int32("stepLost", state.StepLost).
		Uint32("stepSequence", state.StepSequence).
		Uint32("stepLossReports", state.StepLossReports).
		Uint32("lossPermille", state.LossPermille).
		Uint32("achieved", state.Achieved).
		Stringer("reason", state.Reason).
		Msg("video bitrate step")
	kbps := target / 1000
	if kbps == videoBitrateLimit {
		return
	}
	bitrateLogger.Debug().
		Uint32("kbps", kbps).
		Uint32("previousKbps", videoBitrateLimit).
		Uint32("ceilingKbps", ceiling).
		Uint32("remb", state.Remb).
		Uint32("achieved", state.Achieved).
		Uint32("lossPermille", state.LossPermille).
		Stringer("reason", state.Reason).
		Msg("video bitrate")
	setVideoBitrateLimit(kbps)
}
