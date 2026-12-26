package adaptivebitrate

type Reason int

const (
	Hold Reason = iota
	Cut
	Ignored
	Restore
	Ceiling
	reasonCount
)

func (r Reason) String() string {
	switch r {
	case Hold:
		return "hold"
	case Cut:
		return "cut"
	case Ignored:
		return "ignored"
	case Restore:
		return "restore"
	case Ceiling:
		return "ceiling"
	}
	return "unknown"
}

// LossCutPermille is the share of lost packets from which an interval is lossy.
const LossCutPermille = 20

const (
	stepIntervalMS    = 1000
	reportStaleMS     = 5000
	floorBPS          = 256000
	restoreMinStepBPS = 32000
	probeCooldownMS   = 3000
	lossMinPackets    = 20
	lossArmMS         = 30000
)

type Controller struct {
	target, ceiling, remb uint32
	rembReports           uint32
	consumedRemb          uint32
	rembDecreases         uint32
	consumedDecreases     uint32
	rembMS, stepMS        int64
	probeAfterMS          int64
	sentBytes             uint64
	stalls                uint64
	slotDrops             uint64
	achieved              uint32
	evaluatedRemb         uint32
	lossReports           uint32
	lost                  int32
	sequence              uint32
	stepLost              int32
	stepSequence          uint32
	stepLossReports       uint32
	lossPermille          uint32
	previousIntervalLossy bool
	lossArmedUntilMS      int64
	decisions             [reasonCount]uint32
	reason                Reason
}

type State struct {
	Target          uint32
	Ceiling         uint32
	Remb            uint32
	RembReports     uint32
	RembDecreases   uint32
	StepMS          int64
	StepBytes       uint64
	StepStalls      uint64
	StepSlotDrops   uint64
	StepRemb        uint32
	StepReports     uint32
	StepDecreases   uint32
	StepLost        int32
	StepSequence    uint32
	StepLossReports uint32
	LossPermille    uint32
	Achieved        uint32
	Reason          Reason
	Cuts            uint32
	Restores        uint32
}

func (c *Controller) State() State {
	return State{
		Target:          c.target,
		Ceiling:         c.ceiling,
		Remb:            c.remb,
		RembReports:     c.rembReports,
		RembDecreases:   c.rembDecreases,
		StepMS:          c.stepMS,
		StepBytes:       c.sentBytes,
		StepStalls:      c.stalls,
		StepSlotDrops:   c.slotDrops,
		StepRemb:        c.evaluatedRemb,
		StepReports:     c.consumedRemb,
		StepDecreases:   c.consumedDecreases,
		StepLost:        c.stepLost,
		StepSequence:    c.stepSequence,
		StepLossReports: c.stepLossReports,
		LossPermille:    c.lossPermille,
		Achieved:        c.achieved,
		Reason:          c.reason,
		Cuts:            c.decisions[Cut],
		Restores:        c.decisions[Restore],
	}
}

func (c *Controller) Remb(bps uint32, nowMS int64) {
	if c.rembReports == 0 || bps < c.remb {
		c.rembDecreases++
	}
	c.remb = bps
	c.rembMS = nowMS
	c.rembReports++
}

func (c *Controller) Loss(cumulativeLost int32, highestSequence uint32) {
	c.lost = cumulativeLost
	c.sequence = highestSequence
	c.lossReports++
}

func (c *Controller) intervalLossPermille() (permille, expected uint32) {
	if c.stepLossReports != 0 && c.lossReports != c.stepLossReports {
		expected = c.sequence - c.stepSequence
		lost := int64(c.lost) - int64(c.stepLost)
		if expected != 0 && expected < 0x80000000 && lost > 0 {
			permille = uint32(min(1000, lost*1000/int64(expected)))
		}
	}
	if c.lossReports != c.stepLossReports {
		c.stepLost = c.lost
		c.stepSequence = c.sequence
		c.stepLossReports = c.lossReports
	}
	return permille, expected
}

func ninetyPercent(bps uint32) uint32 {
	return uint32(uint64(bps) * 9 / 10)
}

func (c *Controller) Step(ceiling uint32, sentBytes, stalls, slotDrops uint64, nowMS int64) uint32 {
	if ceiling > c.ceiling || c.target > ceiling {
		c.ceiling = ceiling
		c.target = ceiling
		c.reason = Ceiling
		c.stepMS = nowMS
		c.sentBytes = sentBytes
		c.stalls = stalls
		c.slotDrops = slotDrops
		c.probeAfterMS = nowMS + probeCooldownMS
		return ceiling
	}
	c.ceiling = ceiling
	elapsed := nowMS - c.stepMS
	if elapsed < stepIntervalMS {
		return c.target
	}
	var delta uint64
	if sentBytes >= c.sentBytes {
		delta = sentBytes - c.sentBytes
	}
	c.achieved = uint32(delta * 8000 / uint64(elapsed))
	c.sentBytes = sentBytes
	c.stepMS = nowMS

	newLossReport := c.lossReports != c.stepLossReports
	var expected uint32
	c.lossPermille, expected = c.intervalLossPermille()
	intervalLossy := expected >= lossMinPackets && c.lossPermille >= LossCutPermille
	lossy := intervalLossy && c.previousIntervalLossy
	if newLossReport {
		c.previousIntervalLossy = intervalLossy
	}
	if lossy {
		c.lossArmedUntilMS = nowMS + lossArmMS
	}
	armed := nowMS < c.lossArmedUntilMS
	stalled := stalls != c.stalls || (armed && slotDrops != c.slotDrops)
	c.stalls = stalls
	c.slotDrops = slotDrops
	limited := !stalled && c.achieved < c.target-c.target/4
	fresh := c.rembReports != 0 && nowMS-c.rembMS <= reportStaleMS
	newFeedback := fresh && c.rembReports != c.consumedRemb
	decreased := newFeedback && c.rembDecreases != c.consumedDecreases
	c.consumedRemb = c.rembReports
	c.evaluatedRemb = c.remb
	c.consumedDecreases = c.rembDecreases
	if stalled || decreased || lossy {
		c.probeAfterMS = nowMS + probeCooldownMS
	}
	target := c.target
	reason := Hold
	floor := min(floorBPS, ceiling)
	limit := max(floor, min(ceiling, ninetyPercent(c.remb)))
	switch {
	case lossy:
		cut := max(floor, ninetyPercent(min(c.achieved, target)))
		if fresh && c.remb > 0 {
			cut = min(cut, limit)
		}
		if cut < target {
			target = cut
			reason = Cut
		}
		c.decisions[reason]++
	case newFeedback:
		switch {
		case !limited && limit < target && c.remb < c.achieved && (stalled || (armed && decreased)):
			target = limit
			reason = Cut
		case !stalled && !decreased && c.remb > 0 && target < ceiling && (limited || nowMS >= c.probeAfterMS):
			increase := max(target/10, restoreMinStepBPS)
			if limited {
				increase = target
			}
			target = uint32(min(uint64(target)+uint64(increase), uint64(ceiling)))
			reason = Restore
		case limited && limit < target:
			reason = Ignored
		}
		c.decisions[reason]++
	}
	c.target = target
	c.reason = reason
	return target
}
