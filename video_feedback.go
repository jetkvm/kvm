package kvm

import (
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jetkvm/kvm/internal/adaptivebitrate"
	"github.com/jetkvm/kvm/internal/osservices"
	"github.com/pion/rtcp"
)

var videoFeedbackEpoch = time.Now()

// videoFeedback follows what the browser reports about the route of the
// service video: its bandwidth estimate and the lost packets.
type videoFeedback struct {
	sentBytes atomic.Uint64
	// The browser lost more than the KVM sends again.
	overrun atomic.Bool

	mu         sync.Mutex
	controller adaptivebitrate.Controller
	ssrc       uint32
}

func (f *videoFeedback) handle(packet rtcp.Packet) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch p := packet.(type) {
	case *rtcp.ReceiverEstimatedMaximumBitrate:
		if len(p.SSRCs) > 0 && !slices.Contains(p.SSRCs, f.ssrc) {
			return
		}
		f.controller.Remb(uint32(min(p.Bitrate, 1<<31)), time.Since(videoFeedbackEpoch).Milliseconds())
	case *rtcp.ReceiverReport:
		for _, report := range p.Reports {
			if report.SSRC == f.ssrc {
				// The cumulative loss is a signed 24-bit number.
				f.controller.Loss(int32(report.TotalLost<<8)>>8, report.LastSequenceNumber)
			}
		}
	}
}

// step is the route after the controller's next evaluation.
func (f *videoFeedback) step(ceilingBPS uint32) osservices.VideoNetwork {
	f.mu.Lock()
	defer f.mu.Unlock()
	before := f.controller.State()
	f.controller.Step(ceilingBPS, f.sentBytes.Load(), 0, 0, time.Since(videoFeedbackEpoch).Milliseconds())
	state := f.controller.State()
	network := osservices.VideoNetwork{
		Adaptive:     true,
		NewRoute:     before.Ceiling == 0,
		Interval:     before.Ceiling != 0 && state.StepMS != before.StepMS,
		EstimateKbps: state.Target / 1000,
		Cut:          state.Reason == adaptivebitrate.Cut,
		SentKbps:     state.Achieved / 1000,
		Overrun:      f.overrun.Swap(false),
	}
	if network.Interval {
		// The first estimate counts as a decrease and tells nothing yet.
		network.Slower = before.StepReports != 0 && state.StepDecreases != before.StepDecreases && state.Remb < state.Achieved
		if before.StepLossReports != 0 && state.StepLossReports != before.StepLossReports {
			network.Lossy = state.LossPermille >= adaptivebitrate.LossCutPermille
			belowSent := state.StepReports != 0 && state.Remb < state.Achieved/10*9
			network.Clear = !network.Lossy && !network.Slower && !belowSent
		}
	}
	return network
}
