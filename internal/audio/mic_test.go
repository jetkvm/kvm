package audio

import (
	"math"
	"testing"
	"time"
)

const micFrame = MicSampleRate / 50

type fakeHost struct {
	rate      float64
	start     time.Time
	now       *time.Time
	consumed  int
	queue     []int16
	xrun      bool
	played    []int16
	gain      HostGain
	gainKnown bool
	resets    int
}

func newFakeHost(now *time.Time, ppm float64) *fakeHost {
	return &fakeHost{rate: MicSampleRate * (1 + ppm/1e6), start: *now, now: now}
}

func (h *fakeHost) advance() {
	due := int(h.now.Sub(h.start).Seconds() * h.rate)
	n := due - h.consumed
	if n <= 0 || h.xrun {
		h.consumed = max(h.consumed, due)
		return
	}
	h.consumed = due
	if n > len(h.queue) {
		h.played = append(h.played, h.queue...)
		h.queue = h.queue[:0]
		h.xrun = true
		return
	}
	h.played = append(h.played, h.queue[:n]...)
	h.queue = h.queue[n:]
}

func (h *fakeHost) Queued() (int, error) {
	h.advance()
	if h.xrun {
		return 0, ErrUnderrun
	}
	return len(h.queue), nil
}

func (h *fakeHost) Write(pcm []int16) (int, error) {
	h.advance()
	if h.xrun {
		return 0, ErrUnderrun
	}
	n := min(len(pcm), micBufferFrames-len(h.queue))
	h.queue = append(h.queue, pcm[:n]...)
	return n, nil
}

func (h *fakeHost) Reset() error {
	h.advance()
	h.queue = h.queue[:0]
	h.xrun = false
	h.resets++
	return nil
}

func (h *fakeHost) HostGain() (HostGain, bool) { return h.gain, h.gainKnown }
func (h *fakeHost) Close()                     {}

type micSim struct {
	t    *testing.T
	now  time.Time
	host *fakeHost
	mic  *Microphone
	enc  *G722Encoder
	ts   uint32
	tick time.Time
}

func newMicSim(t *testing.T, ppm float64) *micSim {
	s := &micSim{t: t, now: time.Unix(1000, 0)}
	s.host = newFakeHost(&s.now, ppm)
	s.mic = newMicrophone(s.host, s.now)
	s.enc = NewG722Encoder()
	s.tick = s.now
	if err := s.mic.restart(s.now); err != nil {
		t.Fatal(err)
	}
	return s
}

func (s *micSim) packet(pcm []int16) MicPacket {
	code := make([]byte, len(pcm)/2)
	s.enc.Encode(code, pcm)
	p := MicPacket{Codec: CodecG722, Timestamp: s.ts, Payload: code}
	s.ts += uint32(len(pcm) / 2)
	return p
}

func (s *micSim) advanceTo(t time.Time) {
	for !s.tick.Add(micTick).After(t) {
		s.tick = s.tick.Add(micTick)
		s.now = s.tick
		if err := s.mic.tick(s.now); err != nil {
			s.t.Fatal(err)
		}
	}
	s.now = t
}

func (s *micSim) deliver(p MicPacket) {
	if err := s.mic.handlePacket(p, s.now); err != nil {
		s.t.Fatal(err)
	}
}

func (s *micSim) stream(d time.Duration, pcm func(i int) []int16, arrive func(i int) time.Duration, skip func(i int) bool) {
	start := s.now
	type pending struct {
		at time.Time
		p  MicPacket
	}
	var queue []pending
	frames := int(d / (20 * time.Millisecond))
	for i := 0; i < frames; i++ {
		p := s.packet(pcm(i))
		if skip != nil && skip(i) {
			continue
		}
		at := start.Add(time.Duration(i)*20*time.Millisecond + arrive(i))
		queue = append(queue, pending{at, p})
	}
	for len(queue) > 0 {
		next := 0
		for i := range queue {
			if queue[i].at.Before(queue[next].at) {
				next = i
			}
		}
		s.advanceTo(queue[next].at)
		s.deliver(queue[next].p)
		queue = append(queue[:next], queue[next+1:]...)
	}
	s.advanceTo(start.Add(d))
}

func silentFrame(int) []int16  { return make([]int16, micFrame) }
func onTime(int) time.Duration { return 0 }

func TestMicrophoneFollowsHostClockDrift(t *testing.T) {
	for _, ppm := range []float64{-300, 300} {
		s := newMicSim(t, ppm)
		s.stream(10*time.Minute, silentFrame, onTime, nil)
		st := s.mic.Stats()
		if st.Underruns != 0 || st.Skipped != 0 {
			t.Errorf("%+.0f ppm: %d underruns, %d skipped packets", ppm, st.Underruns, st.Skipped)
		}
		drift := int(10 * 60 * MicSampleRate * max(ppm, -ppm) / 1e6)
		corrected := int(st.Dropped + st.Inserted)
		slack := micBand + micTargetInitial - micTargetMin + micFrame
		if corrected < drift-slack || corrected > drift+slack {
			t.Errorf("%+.0f ppm: corrected %d samples (dropped %d, inserted %d) for %d samples of drift", ppm, corrected, st.Dropped, st.Inserted, drift)
		}
		if ppm > 0 && st.Inserted < st.Dropped || ppm < 0 && st.Dropped < st.Inserted {
			t.Errorf("%+.0f ppm: corrected in the wrong direction: dropped %d, inserted %d", ppm, st.Dropped, st.Inserted)
		}
		if lo, hi := st.TargetMs-30, st.TargetMs+30; st.QueuedMs < lo || st.QueuedMs > hi {
			t.Errorf("%+.0f ppm: %d ms queued, target %d ms", ppm, st.QueuedMs, st.TargetMs)
		}
	}
}

func TestMicrophoneAbsorbsNetworkJitter(t *testing.T) {
	s := newMicSim(t, 0)
	burst := func(i int) time.Duration { return time.Duration(2-i%3) * 20 * time.Millisecond }
	s.stream(time.Minute, silentFrame, burst, nil)
	st := s.mic.Stats()
	if st.Underruns > 2 {
		t.Errorf("%d underruns with 60 ms bursts", st.Underruns)
	}
	if st.TargetMs > 120 {
		t.Errorf("target grew to %d ms for 40 ms of jitter", st.TargetMs)
	}
	before := st.Underruns
	s.stream(time.Minute, silentFrame, burst, nil)
	if after := s.mic.Stats().Underruns; after != before {
		t.Errorf("%d more underruns after the target adapted", after-before)
	}
}

func TestMicrophoneTargetDecaysWhenTheNetworkCalms(t *testing.T) {
	s := newMicSim(t, 0)
	for range 4 {
		s.mic.latency.underrun(s.now)
	}
	high := s.mic.latency.target
	s.stream(3*time.Minute, silentFrame, onTime, nil)
	if got := s.mic.latency.target; got >= high || got < micTargetMin {
		t.Fatalf("target %d frames after 3 calm minutes, started at %d", got, high)
	}
}

func TestMicrophoneFillsLostPacketsWithSilence(t *testing.T) {
	s := newMicSim(t, 0)
	every10th := func(i int) bool { return i%10 == 5 }
	s.stream(10*time.Second, silentFrame, onTime, every10th)
	st := s.mic.Stats()
	if st.Lost != 50 {
		t.Errorf("lost %d packets, want 50", st.Lost)
	}
	if st.Underruns != 0 || st.Skipped != 0 {
		t.Errorf("%d underruns, %d skipped packets", st.Underruns, st.Skipped)
	}
}

func TestMicrophoneDropsLatePackets(t *testing.T) {
	s := newMicSim(t, 0)
	s.stream(time.Second, silentFrame, onTime, nil)
	old := s.packet(silentFrame(0))
	old.Timestamp -= 4 * micFrame / 2
	s.deliver(old)
	if st := s.mic.Stats(); st.Late != 1 {
		t.Fatalf("late %d, want 1", st.Late)
	}
}

func TestMicrophoneResyncsOnTimestampJump(t *testing.T) {
	s := newMicSim(t, 0)
	s.stream(time.Second, silentFrame, onTime, nil)
	s.ts += 90000
	queuedBefore := len(s.host.queue)
	s.deliver(s.packet(silentFrame(0)))
	st := s.mic.Stats()
	if st.Lost != 0 || st.Late != 0 {
		t.Fatalf("a timestamp jump counted as lost %d, late %d", st.Lost, st.Late)
	}
	if len(s.host.queue) > queuedBefore+micFrame {
		t.Fatalf("a timestamp jump inserted %d samples of silence", len(s.host.queue)-queuedBefore-micFrame)
	}
}

func TestMicrophonePlaysSilenceWhenTheBrowserStops(t *testing.T) {
	s := newMicSim(t, 0)
	s.stream(time.Second, silentFrame, onTime, nil)
	s.advanceTo(s.now.Add(5 * time.Second))
	st := s.mic.Stats()
	if st.Underruns != 0 {
		t.Fatalf("%d underruns while the browser sent nothing", st.Underruns)
	}
	if !st.HostListening {
		t.Fatal("the host reads, but HostListening is false")
	}
	if lo := st.TargetMs - micBand*1000/MicSampleRate; st.QueuedMs < lo {
		t.Fatalf("%d ms of silence queued while the browser sends nothing, want at least %d", st.QueuedMs, lo)
	}
}

func silentWindows(pcm []int16) int {
	const window = MicSampleRate / 100
	n := 0
	for i := 0; i+window <= len(pcm); i += window {
		if peak(pcm[i:i+window]) < 100 {
			n++
		}
	}
	return n
}

func TestMicrophoneStartsAtTargetWhenTheHostStartsReading(t *testing.T) {
	s := newMicSim(t, 0)
	s.host.rate = 0
	loud := func(int) []int16 { return tone(micFrame, 1000, 8000) }
	s.stream(3*time.Second, loud, onTime, nil)
	st := s.mic.Stats()
	if st.HostListening {
		t.Fatal("HostListening is true while the host reads nothing")
	}
	if len(s.host.queue) > s.mic.latency.target {
		t.Fatalf("%d samples wait while the host reads nothing, want at most the %d-sample target", len(s.host.queue), s.mic.latency.target)
	}

	s.host.rate = MicSampleRate
	s.host.start = s.now
	s.host.consumed = 0
	s.stream(200*time.Millisecond, loud, onTime, nil)
	st = s.mic.Stats()
	if !st.HostListening {
		t.Fatal("HostListening is false while the host reads")
	}
	if lo, hi := st.TargetMs-20, st.TargetMs+20; st.QueuedMs < lo || st.QueuedMs > hi {
		t.Fatalf("%d ms queued 200 ms after the host started reading, want %d to %d", st.QueuedMs, lo, hi)
	}

	played := len(s.host.played)
	s.stream(2*time.Second, loud, onTime, nil)
	st = s.mic.Stats()
	if st.Dropped+st.Inserted != 0 {
		t.Errorf("matched clocks, but drift correction dropped %d and inserted %d samples", st.Dropped, st.Inserted)
	}
	if gaps := silentWindows(s.host.played[played:]); gaps != 0 {
		t.Errorf("%d silent 10 ms windows in a continuous tone", gaps)
	}
}

func TestMicrophoneNoticesWhenTheHostStopsReading(t *testing.T) {
	s := newMicSim(t, 0)
	s.stream(time.Second, silentFrame, onTime, nil)
	for range 8 {
		s.deliver(s.packet(silentFrame(0)))
	}
	s.advanceTo(s.now.Add(5 * time.Millisecond))
	s.host.advance()
	s.host.rate = 0
	s.host.start = s.now
	s.host.consumed = 0
	s.stream(time.Second, silentFrame, onTime, nil)
	if st := s.mic.Stats(); st.HostListening {
		t.Fatalf("HostListening is true one second after the host stopped reading, %d ms queued", st.QueuedMs)
	}
}

func TestMicrophonePlaysSlightlyLatePacketsWithoutGaps(t *testing.T) {
	s := newMicSim(t, 0)
	loud := func(int) []int16 { return tone(micFrame, 1000, 8000) }
	s.stream(time.Second, loud, onTime, nil)
	late := func(i int) time.Duration {
		switch i % 25 {
		case 12:
			return 25 * time.Millisecond
		case 13:
			return 5 * time.Millisecond
		}
		return 0
	}
	played := len(s.host.played)
	s.stream(5*time.Second, loud, late, nil)
	if gaps := silentWindows(s.host.played[played:]); gaps != 0 {
		t.Errorf("%d silent 10 ms windows when one packet in 25 arrives 25 ms late", gaps)
	}
	if st := s.mic.Stats(); st.Underruns != 0 {
		t.Errorf("%d underruns when one packet in 25 arrives 25 ms late", st.Underruns)
	}
}

func TestMicrophoneKeepsLatencyAfterANetworkStall(t *testing.T) {
	s := newMicSim(t, 0)
	s.stream(2*time.Second, silentFrame, onTime, nil)
	stall := func(i int) time.Duration {
		if i >= 10 && i < 14 {
			return time.Duration(14-i) * 20 * time.Millisecond
		}
		return 0
	}
	s.stream(2*time.Second, silentFrame, stall, nil)
	st := s.mic.Stats()
	if limit := st.TargetMs + 20; st.QueuedMs > limit {
		t.Errorf("%d ms queued after an 80 ms stall, want at most %d", st.QueuedMs, limit)
	}
	if st.Skipped != 0 {
		t.Errorf("skipped %d packets after an 80 ms stall", st.Skipped)
	}
}

func TestMicrophoneSkipsABurstInsteadOfStretching(t *testing.T) {
	s := newMicSim(t, 0)
	s.stream(time.Second, silentFrame, onTime, nil)
	for range 8 {
		s.deliver(s.packet(silentFrame(0)))
	}
	st := s.mic.Stats()
	if st.Skipped == 0 {
		t.Fatal("a 160 ms burst went into the queue")
	}
	if limit := (s.mic.latency.target + micSkipMargin + micFrame) * 1000 / MicSampleRate; len(s.host.queue)*1000/MicSampleRate > limit {
		t.Fatalf("%d ms queued after a burst, want at most %d", len(s.host.queue)*1000/MicSampleRate, limit)
	}
}

func peak(pcm []int16) int {
	p := 0
	for _, s := range pcm {
		p = max(p, int(s), -int(s))
	}
	return p
}

func TestMicrophoneAppliesHostVolumeAndMute(t *testing.T) {
	loud := func(int) []int16 { return tone(micFrame, 1000, 16000) }
	cases := []struct {
		name     string
		gain     HostGain
		min, max int
	}{
		{"0 dB", HostGain{VolumeDB: 0}, 14000, 18000},
		{"-6 dB", HostGain{VolumeDB: -6}, 7000, 9000},
		{"muted", HostGain{Muted: true}, 0, 0},
	}
	for _, tc := range cases {
		s := newMicSim(t, 0)
		s.host.gain, s.host.gainKnown = tc.gain, true
		s.stream(2*time.Second, loud, onTime, nil)
		got := peak(s.host.played[len(s.host.played)-MicSampleRate/2:])
		if got < tc.min || got > tc.max {
			t.Errorf("%s: peak %d, want %d to %d", tc.name, got, tc.min, tc.max)
		}
	}
}

func TestMicrophoneDecodesPCMU(t *testing.T) {
	s := newMicSim(t, 0)
	src := tone(micFrame/2, 500, 12000)
	payload := make([]byte, len(src))
	for i, v := range src {
		payload[i] = LinearToPCMU(v)
	}
	pcm := s.mic.decoder.decode(MicPacket{Codec: CodecPCMU, Payload: payload})
	if len(pcm) != micFrame {
		t.Fatalf("%d samples from %d PCMU bytes, want %d", len(pcm), len(payload), micFrame)
	}
	for i := 1; i < len(src); i++ {
		if d := int(pcm[2*i+1]) - int(src[i]); d > 400 || d < -400 {
			t.Fatalf("sample %d: %d, want about %d", i, pcm[2*i+1], src[i])
		}
	}
}

func stretchInFrames(src []int16, direction int) []int16 {
	var st stretcher
	var out, scratch []int16
	for i := 0; i < len(src); i += micFrame {
		scratch = st.apply(scratch, src[i:min(i+micFrame, len(src))], direction)
		out = append(out, scratch...)
	}
	return out
}

func TestStretcherChangesTheLengthByOneSampleInAThousand(t *testing.T) {
	src := make([]int16, 20*micStretchEvery)
	for direction, want := range map[int]int{1: len(src) - 20, -1: len(src) + 20, 0: len(src)} {
		if got := len(stretchInFrames(src, direction)); got < want-1 || got > want+1 {
			t.Errorf("direction %+d: %d samples from %d, want about %d", direction, got, len(src), want)
		}
	}
}

func TestStretcherPassesSamplesThroughWithoutACorrection(t *testing.T) {
	src := tone(10*micFrame, 1000, 10000)
	got := stretchInFrames(src, 0)
	const delay = micStretchTaps / 2
	for i := 0; i+delay < len(got); i++ {
		if got[i+delay] != src[i] {
			t.Fatalf("sample %d is %d, want sample %d of the input (%d)", i+delay, got[i+delay], i, src[i])
		}
	}
}

func TestStretcherKeepsAToneFreeOfClicks(t *testing.T) {
	const amplitude = 10000.0
	const delay = micStretchTaps / 2
	for _, hz := range []float64{300, 2100, 6000} {
		for _, direction := range []int{1, -1} {
			src := tone(2*MicSampleRate, hz, amplitude)
			got := stretchInFrames(src, direction)
			step := float64(micStretchEvery+direction) / micStretchEvery
			worst := 0.0
			for i := micStretchTaps; i < len(got); i++ {
				want := amplitude * math.Sin(2*math.Pi*hz*(float64(i)*step-delay)/MicSampleRate)
				worst = max(worst, math.Abs(float64(got[i])-want))
			}
			if worst > amplitude/200 {
				t.Errorf("%.0f Hz, direction %+d: a sample is %.0f away from the tone of amplitude %.0f, want at most %.0f", hz, direction, worst, amplitude, amplitude/200)
			}
		}
	}
}

func BenchmarkMicrophonePacket(b *testing.B) {
	now := time.Unix(1000, 0)
	host := newFakeHost(&now, 0)
	host.gain, host.gainKnown = HostGain{VolumeDB: -10}, true
	m := newMicrophone(host, now)
	enc := NewG722Encoder()
	code := make([]byte, micFrame/2)
	enc.Encode(code, tone(micFrame, 1000, 10000))
	var ts uint32
	for b.Loop() {
		now = now.Add(20 * time.Millisecond)
		_ = m.handlePacket(MicPacket{Codec: CodecG722, Timestamp: ts, Payload: code}, now)
		ts += micFrame / 2
	}
}
