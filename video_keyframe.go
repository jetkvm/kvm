package kvm

import (
	"sync"
	"time"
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
