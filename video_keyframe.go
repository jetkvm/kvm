package kvm

import (
	"bytes"
	"sync"
	"time"

	"github.com/jetkvm/kvm/internal/native"
)

const hardwareKeyframeMinInterval = 300 * time.Millisecond

type keyframeRequester struct {
	mu      sync.Mutex
	last    time.Time
	pending bool
	send    func() error
}

var hardwareKeyframes = keyframeRequester{send: func() error { return nativeInstance.VideoRequestKeyframe() }}

func requestVideoKeyframe() {
	if osServicesOwnsVideo() {
		osServicesKeyframeRequest()
		return
	}
	hardwareKeyframes.request()
}

func (k *keyframeRequester) request() {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.pending {
		return
	}
	k.pending = true
	wait := time.Until(k.last.Add(hardwareKeyframeMinInterval))
	time.AfterFunc(max(wait, 0), k.fire)
}

func (k *keyframeRequester) fire() {
	k.mu.Lock()
	k.pending = false
	k.last = time.Now()
	k.mu.Unlock()
	if err := k.send(); err != nil {
		nativeLogger.Warn().Err(err).Msg("failed to request a video keyframe")
	}
}

const keyframeRetryFrames = 60

func isKeyframe(frame []byte, codec int) bool {
	_, nal, found := bytes.Cut(frame[:min(len(frame), 64)], []byte{0, 0, 1})
	if !found || len(nal) == 0 {
		return false
	}
	if codec == native.VideoCodecH265 {
		nalType := nal[0] >> 1 & 0x3f
		return nalType >= 16 && nalType <= 21 || nalType == 32
	}
	nalType := nal[0] & 0x1f
	return nalType == 5 || nalType == 7
}
