package kvm

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/pion/rtcp"
)

// The browser sends its estimate and its loss report at different times, so an
// interval can have only the estimate.
func TestVideoFeedbackReportsAnEstimateBelowTheBitrate(t *testing.T) {
	epoch := videoFeedbackEpoch
	t.Cleanup(func() { videoFeedbackEpoch = epoch })
	synctest.Test(t, testVideoFeedbackBelowTheBitrate)
}

func testVideoFeedbackBelowTheBitrate(t *testing.T) {
	videoFeedbackEpoch = time.Now()
	const ssrc = 1
	feedback := videoFeedback{ssrc: ssrc}
	interval := func(packets ...rtcp.Packet) (slower, clear bool) {
		time.Sleep(time.Second)
		feedback.sentBytes.Add(1e6)
		for _, packet := range packets {
			feedback.handle(packet)
		}
		network := feedback.step(15e6)
		return network.Slower, network.Clear
	}
	estimate := func(bps float32) rtcp.Packet {
		return &rtcp.ReceiverEstimatedMaximumBitrate{Bitrate: bps, SSRCs: []uint32{ssrc}}
	}
	noLoss := func(sequence uint32) rtcp.Packet {
		return &rtcp.ReceiverReport{Reports: []rtcp.ReceptionReport{{SSRC: ssrc, LastSequenceNumber: sequence}}}
	}

	interval()
	interval(estimate(9e6), noLoss(1000))
	if slower, clear := interval(estimate(9e6), noLoss(2000)); slower || !clear {
		t.Fatalf("steady estimate: slower %v, clear %v", slower, clear)
	}
	if slower, clear := interval(estimate(5e6)); !slower || clear {
		t.Fatalf("falling estimate without a loss report: slower %v, clear %v", slower, clear)
	}
	if slower, clear := interval(); slower || clear {
		t.Fatalf("no report: slower %v, clear %v", slower, clear)
	}
	if slower, clear := interval(estimate(5e6), noLoss(4000)); slower || clear {
		t.Fatalf("steady estimate below the bitrate: slower %v, clear %v", slower, clear)
	}
}
