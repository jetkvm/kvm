package osservices

// The video rate controller: a target bitrate and frame-rate cap that follow
// the network's estimate below a static ceiling (video.config's
// target_kbps and maximum_fps).

const (
	// After any change, no cut for this long: the sender applies the
	// target, and a reopened encoder's IDR crosses the link first.
	videoRateSettleMS = 2000
	// Between a change and a raise; doubled after a raise that had to be
	// cut back within it, up to the maximum.
	videoRateRaiseMS    = 10000
	videoRateRaiseMaxMS = 60000
	// On a new route, between the raises of the climb to the ceiling.
	videoRateClimbMS = 900
	// An overrun route has this long to follow a cut.
	videoRateOverrunMS = 1000
	// Targets move in steps of this many kbps.
	videoRateStepKbps = 100
)

type videoRate struct {
	// The static target, and the target in force.
	ceilingKbps uint32
	kbps        uint32
	// The frame rate is halved.
	lowFPS      bool
	changedMS   int64
	raiseWaitMS int64
	// The last change was a raise.
	raised bool
	// The target before the last raise, to go back to.
	previousKbps uint32
	// The target that a raise failed at, or 0.
	limitKbps uint32
	// The target climbs to the ceiling on a new route.
	climbing bool
	cuts     uint32
	raises   uint32
}

// reset starts at the ceiling.
func (r *videoRate) reset(ceilingKbps uint32, nowMS int64) {
	*r = videoRate{
		ceilingKbps: ceilingKbps,
		kbps:        ceilingKbps,
		changedMS:   nowMS,
		raiseWaitMS: videoRateRaiseMS,
	}
}

// start lowers a target that was just reset, for a route that is not known
// yet. A target above what the route carries loses the first keyframes, and
// the picture stands still for seconds.
func (r *videoRate) start() {
	r.kbps = r.bounded(r.ceilingKbps / 3)
	r.climbing = true
}

// bounded is the target for an estimate: in steps, from a sixteenth of the
// ceiling up to the ceiling.
func (r *videoRate) bounded(kbps uint32) uint32 {
	return max(r.ceilingKbps/16, min(r.ceilingKbps, kbps-kbps%videoRateStepKbps))
}

// next is the next target: the estimate when it is clearly lower, but at
// least half the target, so that one burst of loss (a large keyframe) does
// not take the target to the floor; when it is clearly higher, or reaches
// the ceiling, a raised one.
func (r *videoRate) next(estimate uint32, since int64) uint32 {
	kbps := r.kbps
	if estimate < kbps-kbps/10 && since >= videoRateSettleMS {
		half := (kbps/2 + videoRateStepKbps - 1) / videoRateStepKbps * videoRateStepKbps
		return r.bounded(max(estimate, half))
	}
	if (estimate >= kbps+kbps/5 || estimate >= r.ceilingKbps) && since >= r.raiseWaitMS {
		return r.bounded(min(estimate, r.higher()))
	}
	return kbps
}

// higher is half as much again, in smaller steps from just under a target
// that failed: a small excess shows as a longer queue before it costs
// packets.
func (r *videoRate) higher() uint32 {
	kbps := r.kbps * 3 / 2
	if near := r.limitKbps * 9 / 10; near != 0 && kbps > near {
		return max(near, r.kbps*11/10, r.kbps+videoRateStepKbps)
	}
	return kbps
}

// step is one evaluation with the network's estimate. True when the target
// or the frame rate changed.
func (r *videoRate) step(network *VideoNetwork, estimateKbps uint32, nowMS int64) bool {
	since := nowMS - r.changedMS
	if r.raised && since >= videoRateRaiseMS {
		// The last raise held.
		r.raiseWaitMS = videoRateRaiseMS
		if r.kbps >= r.limitKbps {
			r.limitKbps = 0
		}
	}
	onTrial := r.raised && since < videoRateRaiseMS
	kbps := r.kbps
	switch {
	case onTrial && (network.Lossy || network.Slower):
		kbps = r.previousKbps
		r.limitKbps = r.kbps
	case r.climbing && (network.Lossy || network.Slower):
		kbps = r.bounded(kbps * 2 / 3)
	case r.climbing && estimateKbps >= kbps:
		if network.Clear && since >= videoRateClimbMS {
			kbps = r.bounded(r.higher())
		}
	default:
		kbps = r.next(estimateKbps, since)
	}
	if kbps == r.kbps {
		return false
	}
	raise := kbps > r.kbps
	climbing := r.climbing && raise && kbps < r.ceilingKbps
	r.set(kbps, nowMS)
	r.climbing = climbing
	return true
}

// overrun halves the target at once when the route loses more than the KVM
// may send again. True when the target changed.
func (r *videoRate) overrun(nowMS int64) bool {
	if !r.raised && nowMS-r.changedMS < videoRateOverrunMS {
		return false
	}
	kbps := r.bounded(r.kbps / 2)
	if kbps == r.kbps {
		return false
	}
	r.limitKbps = r.kbps
	r.set(kbps, nowMS)
	r.climbing = false
	return true
}

func (r *videoRate) set(kbps uint32, nowMS int64) {
	raise := kbps > r.kbps
	if !raise && r.raised && nowMS-r.changedMS < videoRateRaiseMS && !r.climbing {
		// The last raise was too much: probe less often.
		r.raiseWaitMS = min(r.raiseWaitMS*2, videoRateRaiseMaxMS)
	}
	// Half the frame rate under 3/32 of the ceiling (1.4 Mbit/s at 1080p);
	// the full rate again from half as much more.
	fpsFloor := r.ceilingKbps * 3 / 32
	r.lowFPS = kbps < fpsFloor || (r.lowFPS && kbps < fpsFloor+fpsFloor/2)
	r.previousKbps = r.kbps
	r.kbps = kbps
	r.raised = raise
	r.changedMS = nowMS
	if raise {
		r.raises++
	} else {
		r.cuts++
	}
}

// hold is called when a new stream starts: no change for videoRateSettleMS,
// and the raise wait starts again.
func (r *videoRate) hold(nowMS int64) {
	r.changedMS = nowMS
}

// fps is the frame-rate cap under fpsCap.
func (r *videoRate) fps(fpsCap uint32) uint32 {
	if r.lowFPS && fpsCap > 1 {
		return fpsCap / 2
	}
	return fpsCap
}
