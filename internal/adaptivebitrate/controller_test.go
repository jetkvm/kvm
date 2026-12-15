package adaptivebitrate

import "testing"

const testCeiling = 7000000

func secondAt(bps uint32) uint64 { return uint64(bps / 8) }

type receiver struct {
	lost     int32
	sequence uint32
}

func (r *receiver) report(c *Controller, packets uint32, lost int32) {
	r.sequence += packets
	r.lost += lost
	c.Loss(r.lost, r.sequence)
}

func expectTarget(t *testing.T, got, want uint32, at int64) {
	t.Helper()
	if got != want {
		t.Fatalf("at %d ms: target %d, want %d", at, got, want)
	}
}

func TestFallingEstimateWithoutLossHolds(t *testing.T) {
	var c Controller
	var r receiver
	var sent uint64
	c.Step(testCeiling, sent, 0, 0, 0)
	c.Remb(250000, 500)
	r.report(&c, 20, 0)
	sent += secondAt(160000)
	expectTarget(t, c.Step(testCeiling, sent, 0, 0, 1000), testCeiling, 1000)
	for i := int64(2); i <= 20; i++ {
		c.Remb(250000+uint32(i/2)*16000, i*1000-100)
		r.report(&c, 700, 0)
		sent += secondAt(testCeiling)
		expectTarget(t, c.Step(testCeiling, sent, 0, 0, i*1000), testCeiling, i*1000)
	}
	c.Remb(300000, 20900)
	r.report(&c, 700, 0)
	sent += secondAt(testCeiling)
	expectTarget(t, c.Step(testCeiling, sent, 0, 0, 21000), testCeiling, 21000)
	if c.decisions[Cut] != 0 {
		t.Fatalf("%d cuts without loss", c.decisions[Cut])
	}
}

func TestLossCutsApplicationLimitedSender(t *testing.T) {
	var c Controller
	var r receiver
	var sent uint64
	c.Step(testCeiling, sent, 0, 0, 0)
	r.report(&c, 250, 0)
	c.Remb(2000000, 900)
	sent += secondAt(2500000)
	expectTarget(t, c.Step(testCeiling, sent, 0, 0, 1000), testCeiling, 1000)
	r.report(&c, 250, 13)
	c.Remb(2000000, 1900)
	sent += secondAt(2500000)
	expectTarget(t, c.Step(testCeiling, sent, 0, 0, 2000), testCeiling, 2000)
	if c.lossPermille != 52 {
		t.Fatalf("loss %d permille, want 52", c.lossPermille)
	}
	r.report(&c, 250, 12)
	c.Remb(2000000, 2900)
	sent += secondAt(2500000)
	expectTarget(t, c.Step(testCeiling, sent, 0, 0, 3000), 1800000, 3000)
	if c.reason != Cut {
		t.Fatalf("reason %v, want cut", c.reason)
	}
	r.report(&c, 180, 9)
	c.Remb(2500000, 3900)
	sent += secondAt(1800000)
	expectTarget(t, c.Step(testCeiling, sent, 0, 0, 4000), 1620000, 4000)
}

func TestTransientLossSpikesHold(t *testing.T) {
	var c Controller
	var r receiver
	var sent uint64
	c.Step(testCeiling, sent, 0, 0, 0)
	r.report(&c, 300, 0)
	c.Remb(4000000, 900)
	sent += secondAt(3000000)
	c.Step(testCeiling, sent, 0, 0, 1000)
	for i := int64(2); i <= 9; i++ {
		lost := int32(13)
		if i&1 == 1 {
			lost = -13
		}
		r.report(&c, 300, lost)
		c.Remb(4000000, i*1000-100)
		sent += secondAt(3000000)
		expectTarget(t, c.Step(testCeiling, sent, 0, 0, i*1000), testCeiling, i*1000)
	}
	if c.decisions[Cut] != 0 {
		t.Fatalf("%d cuts on isolated spikes", c.decisions[Cut])
	}
}

func TestLossThresholdAndSampleSize(t *testing.T) {
	var c Controller
	var r receiver
	var sent uint64
	c.Step(testCeiling, sent, 0, 0, 0)
	r.report(&c, 700, 0)
	c.Remb(3000000, 900)
	sent += secondAt(3000000)
	c.Step(testCeiling, sent, 0, 0, 1000)
	steps := []struct {
		packets uint32
		lost    int32
		want    uint32
	}{
		{1000, 19, testCeiling},
		{15, 10, testCeiling},
		{1000, 20, testCeiling},
		{1000, 20, 2700000},
	}
	for i, s := range steps {
		at := int64(i+2) * 1000
		r.report(&c, s.packets, s.lost)
		c.Remb(3000000, at-100)
		sent += secondAt(3000000)
		expectTarget(t, c.Step(testCeiling, sent, 0, 0, at), s.want, at)
	}
	sent += secondAt(2700000)
	expectTarget(t, c.Step(testCeiling, sent, 0, 0, 6000), 2700000, 6000)
	if c.lossPermille != 0 {
		t.Fatalf("loss %d permille without a new report", c.lossPermille)
	}
}

func TestMotionRecovery(t *testing.T) {
	var c Controller
	var r receiver
	var sent uint64
	c.Step(testCeiling, sent, 0, 0, 0)
	r.report(&c, 700, 0)
	c.Remb(1000000, 900)
	sent += secondAt(testCeiling)
	c.Step(testCeiling, sent, 0, 0, 1000)
	for i := int64(2); i <= 3; i++ {
		r.report(&c, 700, 70)
		c.Remb(1000000, i*1000-100)
		sent += secondAt(testCeiling)
		c.Step(testCeiling, sent, 0, 0, i*1000)
	}
	expectTarget(t, c.target, 900000, 3000)
	for i := int64(4); i <= 37; i++ {
		c.Remb(1000000+uint32(i-3)*16000, i*1000-100)
		r.report(&c, c.target/10000, 0)
		sent += secondAt(c.target)
		c.Step(testCeiling, sent, 0, 0, i*1000)
	}
	expectTarget(t, c.target, testCeiling, 37000)
	if c.decisions[Cut] != 1 || c.decisions[Restore] == 0 {
		t.Fatalf("cuts %d restores %d", c.decisions[Cut], c.decisions[Restore])
	}
}

func TestLossArmsEstimateCuts(t *testing.T) {
	var c Controller
	var r receiver
	var sent uint64
	c.Step(testCeiling, sent, 0, 0, 0)
	r.report(&c, 300, 0)
	c.Remb(1500000, 900)
	sent += secondAt(3000000)
	c.Step(testCeiling, sent, 0, 0, 1000)
	for i := int64(2); i <= 3; i++ {
		r.report(&c, 300, 30)
		c.Remb(1500000, i*1000-100)
		sent += secondAt(3000000)
		c.Step(testCeiling, sent, 0, 0, i*1000)
	}
	expectTarget(t, c.target, 1350000, 3000)
	r.report(&c, 150, 0)
	c.Remb(1200000, 3900)
	sent += secondAt(1350000)
	expectTarget(t, c.Step(testCeiling, sent, 0, 0, 4000), 1080000, 4000)
	for i := int64(5); i <= 33; i++ {
		r.report(&c, 110, 0)
		c.Remb(1200000, i*1000-100)
		sent += secondAt(c.target)
		c.Step(testCeiling, sent, 0, 0, i*1000)
	}
	before := c.target
	r.report(&c, 110, 0)
	c.Remb(before/2, 33900)
	sent += secondAt(before)
	expectTarget(t, c.Step(testCeiling, sent, 0, 0, 34000), before, 34000)
}

func TestSlotDropsCountOnlyAfterLoss(t *testing.T) {
	var c Controller
	var r receiver
	var sent, drops uint64
	c.Step(testCeiling, sent, 0, drops, 0)
	for i := int64(1); i <= 5; i++ {
		r.report(&c, 600, 0)
		c.Remb(4000000, i*1000-100)
		sent += secondAt(6000000)
		drops += 3
		expectTarget(t, c.Step(testCeiling, sent, 0, drops, i*1000), testCeiling, i*1000)
	}
	for i := int64(6); i <= 7; i++ {
		r.report(&c, 600, 30)
		c.Remb(4000000, i*1000-100)
		sent += secondAt(6000000)
		c.Step(testCeiling, sent, 0, drops, i*1000)
	}
	expectTarget(t, c.target, 3600000, 7000)
	r.report(&c, 360, 0)
	c.Remb(3000000, 7900)
	sent += secondAt(3600000)
	drops += 2
	expectTarget(t, c.Step(testCeiling, sent, 0, drops, 8000), 2700000, 8000)
	if c.reason != Cut {
		t.Fatalf("reason %v, want cut", c.reason)
	}
}

func TestBackpressureAndProbeGuards(t *testing.T) {
	var c Controller
	var sent uint64
	c.Step(testCeiling, sent, 0, 0, 0)
	c.Remb(1000000, 900)
	sent += secondAt(testCeiling)
	expectTarget(t, c.Step(testCeiling, sent, 1, 0, 1000), 900000, 1000)
	if c.reason != Cut {
		t.Fatalf("reason %v, want cut", c.reason)
	}
	for i := int64(2); i <= 12; i++ {
		sent += secondAt(900000)
		expectTarget(t, c.Step(testCeiling, sent, 1, 0, i*1000), 900000, i*1000)
	}
	for i := int64(13); i <= 16; i++ {
		c.Remb(1000000, i*1000-100)
		sent += secondAt(900000)
		expectTarget(t, c.Step(testCeiling, sent, uint64(i-11), 0, i*1000), 900000, i*1000)
	}
	for i := int64(17); i <= 19; i++ {
		c.Remb(1000000, i*1000-100)
		sent += secondAt(900000)
		c.Step(testCeiling, sent, 5, 0, i*1000)
		if i < 19 {
			expectTarget(t, c.target, 900000, i*1000)
		}
	}
	if c.target != 990000 || c.reason != Restore {
		t.Fatalf("target %d reason %v, want a restore to 990000", c.target, c.reason)
	}
	c.Remb(700000, 19200)
	c.Remb(800000, 19900)
	sent += secondAt(c.target)
	expectTarget(t, c.Step(testCeiling, sent, 5, 0, 20000), 990000, 20000)
	if c.reason != Hold {
		t.Fatalf("reason %v, want hold", c.reason)
	}
	c.Remb(800000, 20900)
	sent += secondAt(c.target)
	expectTarget(t, c.Step(testCeiling, sent, 5, 0, 21000), 990000, 21000)
}

func TestZeroEstimateIsNotLoss(t *testing.T) {
	var c Controller
	var r receiver
	var sent uint64
	expectTarget(t, c.Step(testCeiling, sent, 0, 0, 0), testCeiling, 0)
	r.report(&c, 700, 0)
	c.Remb(0, 900)
	sent += secondAt(testCeiling)
	expectTarget(t, c.Step(testCeiling, sent, 0, 0, 1000), testCeiling, 1000)
	r.report(&c, 700, 140)
	c.Remb(0, 1900)
	sent += secondAt(testCeiling)
	expectTarget(t, c.Step(testCeiling, sent, 0, 0, 2000), testCeiling, 2000)
	r.report(&c, 700, 140)
	c.Remb(0, 2900)
	sent += secondAt(testCeiling)
	expectTarget(t, c.Step(testCeiling, sent, 0, 0, 3000), 6300000, 3000)
}

func TestCeilingChanges(t *testing.T) {
	var c Controller
	c.Step(testCeiling, 0, 0, 0, 0)
	expectTarget(t, c.Step(100000, 0, 0, 0, 8001), 100000, 8001)
	expectTarget(t, c.Step(4000000, 0, 0, 0, 8002), 4000000, 8002)
	if c.reason != Ceiling || c.stepMS != 8002 {
		t.Fatalf("reason %v step %d, want a new interval at the raised ceiling", c.reason, c.stepMS)
	}
	c = Controller{}
	expectTarget(t, c.Step(testCeiling, 12345, 7, 0, 9000), testCeiling, 9000)
	if c.sentBytes != 12345 || c.stalls != 7 {
		t.Fatalf("a new controller did not take the counters as its baseline")
	}
}

func TestLossKeepsCuttingWhileTheEncoderOvershoots(t *testing.T) {
	var c Controller
	var r receiver
	var sent uint64
	c.Step(testCeiling, sent, 0, 0, 0)
	r.report(&c, 700, 0)
	c.Remb(8000000, 900)
	sent += secondAt(3000000)
	c.Step(testCeiling, sent, 0, 0, 1000)
	for i, want := range []uint32{testCeiling, 2700000, 2430000, 2187000} {
		at := int64(i+2) * 1000
		r.report(&c, 1000, 50)
		c.Remb(8000000, at-100)
		sent += secondAt(3000000)
		expectTarget(t, c.Step(testCeiling, sent, 0, 0, at), want, at)
	}
}

func TestLossCutsWhenReportsArriveEveryTwoSeconds(t *testing.T) {
	var c Controller
	var r receiver
	var sent uint64
	c.Step(testCeiling, sent, 0, 0, 0)
	r.report(&c, 700, 0)
	c.Remb(8000000, 900)
	sent += secondAt(3000000)
	c.Step(testCeiling, sent, 0, 0, 1000)
	for i := int64(2); i <= 7; i++ {
		if i%2 == 0 {
			r.report(&c, 1000, 100)
		}
		c.Remb(8000000, i*1000-100)
		sent += secondAt(3000000)
		c.Step(testCeiling, sent, 0, 0, i*1000)
	}
	if c.decisions[Cut] == 0 {
		t.Fatalf("no cut after 6 s at 10%% loss with a report every 2 s, target %d", c.target)
	}
}
