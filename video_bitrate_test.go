package kvm

import (
	"reflect"
	"testing"

	"github.com/jetkvm/kvm/internal/native"
	"github.com/pion/rtcp"
	"github.com/pion/webrtc/v4"
)

type bitrateNative struct {
	native.EmptyNativeInterface
	ceilingKbps uint32
	limits      []uint32
}

func (n *bitrateNative) VideoSetBitrateLimit(kbps uint32) (native.VideoBitrate, error) {
	n.limits = append(n.limits, kbps)
	return native.VideoBitrate{CeilingKbps: n.ceilingKbps}, nil
}

func TestVideoFeedbackReadsOnlyTheVideoStream(t *testing.T) {
	f := &videoFeedback{ssrc: 1111}
	f.handle(&rtcp.ReceiverEstimatedMaximumBitrate{Bitrate: 900000, SSRCs: []uint32{2222}})
	f.handle(&rtcp.ReceiverReport{Reports: []rtcp.ReceptionReport{{SSRC: 2222, TotalLost: 50, LastSequenceNumber: 900}}})
	if s := f.controller.State(); s.RembReports != 0 {
		t.Fatalf("an estimate for another stream counted: %+v", s)
	}
	f.handle(&rtcp.ReceiverEstimatedMaximumBitrate{Bitrate: 1500000, SSRCs: []uint32{1111}})
	f.handle(&rtcp.ReceiverEstimatedMaximumBitrate{Bitrate: 1400000})
	if s := f.controller.State(); s.RembReports != 2 || s.Remb != 1400000 {
		t.Fatalf("estimates for the video stream: %+v", s)
	}
}

func TestVideoBitrateFollowsAutoOnly(t *testing.T) {
	originalNative, originalConfig, originalNow, originalLimit := nativeInstance, config, videoBitrateNow, videoBitrateLimit
	sessionSwitchMu.Lock()
	originalSession := currentSession
	sessionSwitchMu.Unlock()
	t.Cleanup(func() {
		nativeInstance, config, videoBitrateNow, videoBitrateLimit = originalNative, originalConfig, originalNow, originalLimit
		sessionSwitchMu.Lock()
		currentSession = originalSession
		sessionSwitchMu.Unlock()
	})

	track, err := webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeH264}, "video", "kvm")
	if err != nil {
		t.Fatal(err)
	}
	session := &Session{VideoTrack: track, done: make(chan struct{})}
	session.videoFeedback.ssrc = 1111
	sessionSwitchMu.Lock()
	currentSession = session
	sessionSwitchMu.Unlock()
	recorder := &bitrateNative{ceilingKbps: 4000}
	nativeInstance = recorder
	config = &Config{VideoQualityFactor: videoQualityAuto}
	videoBitrateLimit = 0
	var now int64
	videoBitrateNow = func() int64 { return now }

	var sequence uint32
	var lost uint32
	second := func(sentBPS, packets, lostPackets uint32) {
		now += 1000
		session.videoFeedback.sentBytes.Add(uint64(sentBPS / 8))
		sequence += packets
		lost += lostPackets
		session.videoFeedback.handle(&rtcp.ReceiverEstimatedMaximumBitrate{Bitrate: 1500000, SSRCs: []uint32{1111}})
		session.videoFeedback.handle(&rtcp.ReceiverReport{Reports: []rtcp.ReceptionReport{{SSRC: 1111, TotalLost: lost, LastSequenceNumber: sequence}}})
		stepVideoBitrate()
	}

	stepVideoBitrate()
	second(4000000, 400, 0)
	second(4000000, 400, 40)
	second(4000000, 400, 40)
	if want := []uint32{0, 4000, 4000, 4000, 4000, 1350}; !reflect.DeepEqual(recorder.limits, want) {
		t.Fatalf("limits under loss = %v, want %v", recorder.limits, want)
	}

	recorder.limits = nil
	config.VideoQualityFactor = 1
	stepVideoBitrate()
	stepVideoBitrate()
	if want := []uint32{0}; !reflect.DeepEqual(recorder.limits, want) {
		t.Fatalf("limits after a change to High = %v, want %v", recorder.limits, want)
	}

	recorder.limits = nil
	config.VideoQualityFactor = videoQualityAuto
	stepVideoBitrate()
	if want := []uint32{0, 4000}; !reflect.DeepEqual(recorder.limits, want) {
		t.Fatalf("limits after a change back to Auto = %v, want %v", recorder.limits, want)
	}
}
