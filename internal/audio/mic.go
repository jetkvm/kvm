package audio

import (
	"context"
	"errors"
	"math"
	"sync"
	"time"
)

const (
	MicSampleRate = 16000
	micRTPClock   = 8000

	micTargetMin     = MicSampleRate * 40 / 1000
	micTargetInitial = MicSampleRate * 60 / 1000
	micTargetMax     = MicSampleRate * 160 / 1000
	micTargetStep    = MicSampleRate * 20 / 1000
	micTargetDecay   = MicSampleRate * 5 / 1000
	micBand          = MicSampleRate * 20 / 1000
	micSkipMargin    = MicSampleRate * 40 / 1000
	micGuard         = MicSampleRate * 10 / 1000
	micIdleAfter     = 100 * time.Millisecond
	micConcealedFor  = 200 * time.Millisecond
	micStretchEvery  = 1000
	micStretchTaps   = 32
	micStretchBeta   = 8.0
	micStretchShift  = 14
	micStretchUnity  = 1 << micStretchShift
	micMaxGap        = micRTPClock / 5
	micDecayAfter    = 20 * time.Second
	micGainInterval  = 250 * time.Millisecond
	micTick          = 10 * time.Millisecond
	micBufferFrames  = MicSampleRate * 320 / 1000
	micBufferPeriods = 16
	micPeriodFrames  = MicSampleRate * 10 / 1000
)

var ErrUnderrun = errors.New("audio output underrun")

type MicPacket struct {
	Codec     Codec
	Timestamp uint32
	Payload   []byte
}

type MicStats struct {
	Packets       uint64  `json:"packets"`
	Lost          uint64  `json:"lost"`
	Late          uint64  `json:"late"`
	Underruns     uint64  `json:"underruns"`
	Skipped       uint64  `json:"skipped"`
	Dropped       uint64  `json:"dropped"`
	Inserted      uint64  `json:"inserted"`
	QueuedMs      int     `json:"queuedMs"`
	TargetMs      int     `json:"targetMs"`
	HostListening bool    `json:"hostListening"`
	Muted         bool    `json:"muted"`
	VolumeDB      float64 `json:"volumeDb"`
}

type HostGain struct {
	Muted    bool
	VolumeDB float64
}

type pcmOutput interface {
	Queued() (int, error)
	Write(pcm []int16) (int, error)
	Reset() error
	HostGain() (HostGain, bool)
	Close()
}

type micDecoder struct {
	codec Codec
	g722  *G722Decoder
	prev  int16
	buf   []int16
}

func (d *micDecoder) decode(p MicPacket) []int16 {
	if d.g722 == nil || d.codec != p.Codec {
		d.codec = p.Codec
		d.g722 = NewG722Decoder()
		d.prev = 0
	}
	switch p.Codec {
	case CodecG722:
		d.buf = grow(d.buf, 2*len(p.Payload))
		return d.buf[:d.g722.Decode(d.buf, p.Payload)]
	case CodecPCMU:
		d.buf = grow(d.buf, 2*len(p.Payload))
		for i, c := range p.Payload {
			s := PCMUToLinear(c)
			d.buf[2*i] = int16((int(d.prev) + int(s)) / 2)
			d.buf[2*i+1] = s
			d.prev = s
		}
		return d.buf[:2*len(p.Payload)]
	}
	return nil
}

func grow(b []int16, n int) []int16 {
	if cap(b) < n {
		return make([]int16, n)
	}
	return b[:n]
}

type micTimeline struct {
	started bool
	next    uint32
}

func (t *micTimeline) place(p MicPacket, samples int) (gap int, keep bool) {
	ticks := uint32(samples * micRTPClock / MicSampleRate)
	if !t.started {
		t.started = true
		t.next = p.Timestamp + ticks
		return 0, true
	}
	diff := int32(p.Timestamp - t.next)
	switch {
	case diff < -micMaxGap || diff > micMaxGap:
		t.next = p.Timestamp + ticks
		return 0, true
	case diff < 0:
		return 0, false
	}
	t.next = p.Timestamp + ticks
	return int(diff) * MicSampleRate / micRTPClock, true
}

type latencyControl struct {
	target    int
	calmSince time.Time
}

func newLatencyControl(now time.Time) latencyControl {
	return latencyControl{target: micTargetInitial, calmSince: now}
}

func (c *latencyControl) underrun(now time.Time) {
	c.target = min(c.target+micTargetStep, micTargetMax)
	c.calmSince = now
}

func (c *latencyControl) decay(now time.Time) {
	if now.Sub(c.calmSince) >= micDecayAfter {
		c.target = max(c.target-micTargetDecay, micTargetMin)
		c.calmSince = now
	}
}

func (c *latencyControl) skip(queued int) bool {
	return queued > c.target+micSkipMargin
}

func (c *latencyControl) stretch(queued int) int {
	switch {
	case queued > c.target+micBand:
		return 1
	case queued < c.target-micBand:
		return -1
	}
	return 0
}

type stretchKernel [micStretchEvery][micStretchTaps]int16

func besselI0(x float64) float64 {
	sum, term := 1.0, 1.0
	for k := 1.0; term > sum*1e-12; k++ {
		term *= x * x / (4 * k * k)
		sum += term
	}
	return sum
}

var micStretchKernel = sync.OnceValue(func() *stretchKernel {
	const half = micStretchTaps / 2
	var kernel stretchKernel
	for phase := range kernel {
		var taps [micStretchTaps]float64
		sum := 0.0
		for k := range taps {
			d := float64(k-half+1) - float64(phase)/micStretchEvery
			sinc := 1.0
			if d != 0 {
				sinc = math.Sin(math.Pi*d) / (math.Pi * d)
			}
			window := besselI0(micStretchBeta*math.Sqrt(max(0, 1-d*d/(half*half)))) / besselI0(micStretchBeta)
			taps[k] = sinc * window
			sum += taps[k]
		}
		rest, peak := micStretchUnity, 0
		for k := range taps {
			c := int(math.Round(taps[k] / sum * micStretchUnity))
			kernel[phase][k] = int16(c)
			rest -= c
			if taps[k] > taps[peak] {
				peak = k
			}
		}
		kernel[phase][peak] += int16(rest)
	}
	return &kernel
})

type stretcher struct {
	phase     int
	direction int
	history   [micStretchTaps - 1]int16
	input     []int16
}

func (st *stretcher) apply(dst, src []int16, direction int) []int16 {
	dst = dst[:0]
	kernel := micStretchKernel()
	st.input = append(append(st.input[:0], st.history[:]...), src...)
	if direction != 0 {
		st.direction = direction
	}
	end := len(src) * micStretchEvery
	for st.phase < end {
		at, fraction := st.phase/micStretchEvery, st.phase%micStretchEvery
		if direction == 0 && fraction == 0 {
			dst = append(dst, st.input[at+micStretchTaps/2-1])
			st.phase += micStretchEvery
			continue
		}
		taps := &kernel[fraction]
		window := st.input[at : at+micStretchTaps]
		sum := int32(micStretchUnity / 2)
		for k, c := range taps {
			sum += int32(c) * int32(window[k])
		}
		dst = append(dst, int16(min(max(sum>>micStretchShift, math.MinInt16), math.MaxInt16)))
		st.phase += micStretchEvery + st.direction
	}
	st.phase -= end
	copy(st.history[:], st.input[len(st.input)-len(st.history):])
	return dst
}

func gainQ15(g HostGain) int32 {
	if g.Muted {
		return 0
	}
	return int32(math.Round(math.Pow(10, g.VolumeDB/20) * 32768))
}

func applyGain(pcm []int16, q15 int32) {
	if q15 >= 32768 {
		return
	}
	for i, s := range pcm {
		pcm[i] = int16((int32(s) * q15) >> 15)
	}
}

type Microphone struct {
	out     pcmOutput
	packets chan MicPacket

	mu    sync.Mutex
	stats MicStats

	decoder  micDecoder
	timeline micTimeline
	latency  latencyControl
	stretch  stretcher
	gain     int32
	scratch  []int16
	silence  []int16

	lastQueued   int
	concealed    int
	idle         bool
	consumedAt   time.Time
	gainReadAt   time.Time
	lastPacketAt time.Time
}

func newMicrophone(out pcmOutput, now time.Time) *Microphone {
	return &Microphone{
		out:     out,
		packets: make(chan MicPacket, 32),
		latency: newLatencyControl(now),
		gain:    32768,
		silence: make([]int16, micBufferFrames),
	}
}

func (m *Microphone) Push(p MicPacket) bool {
	select {
	case m.packets <- p:
		return true
	default:
		return false
	}
}

func (m *Microphone) Stats() MicStats {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stats
}

func (m *Microphone) update(f func(*MicStats)) {
	m.mu.Lock()
	f(&m.stats)
	m.mu.Unlock()
}

func (m *Microphone) run(ctx context.Context, now func() time.Time) error {
	const idleTick = 50 * time.Millisecond
	ticker := time.NewTicker(idleTick)
	defer ticker.Stop()
	if err := m.restart(now()); err != nil {
		return err
	}
	m.idle = true
	tickPeriod := idleTick
	syncTicker := func() {
		want := micTick
		if m.idle {
			want = idleTick
		}
		if want != tickPeriod {
			ticker.Reset(want)
			tickPeriod = want
		}
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case p := <-m.packets:
			if tickPeriod != micTick {
				ticker.Reset(micTick)
				tickPeriod = micTick
			}
			if err := m.handlePacket(p, now()); err != nil {
				return err
			}
		case <-ticker.C:
			if err := m.tick(now()); err != nil {
				return err
			}
			syncTicker()
		}
	}
}

func (m *Microphone) queued(now time.Time) (int, error) {
	q, err := m.out.Queued()
	if errors.Is(err, ErrUnderrun) {
		m.latency.underrun(now)
		m.update(func(s *MicStats) { s.Underruns++ })
		return 0, m.restart(now)
	}
	if err != nil {
		return 0, err
	}
	if q < m.lastQueued {
		m.consumedAt = now
	}
	m.lastQueued = q
	return q, nil
}

func (m *Microphone) listening(now time.Time) bool {
	return now.Sub(m.consumedAt) < micIdleAfter
}

func (m *Microphone) restart(now time.Time) error {
	if err := m.out.Reset(); err != nil {
		return err
	}
	m.lastQueued = 0
	m.concealed = 0
	return m.write(m.silence[:m.latency.target], now)
}

func (m *Microphone) write(pcm []int16, now time.Time) error {
	for len(pcm) > 0 {
		n, err := m.out.Write(pcm)
		if errors.Is(err, ErrUnderrun) {
			m.latency.underrun(now)
			m.update(func(s *MicStats) { s.Underruns++ })
			return m.restart(now)
		}
		if err != nil {
			return err
		}
		if n == 0 {
			break
		}
		pcm = pcm[n:]
	}
	q, err := m.out.Queued()
	if err == nil {
		m.lastQueued = q
	}
	return nil
}

func (m *Microphone) handlePacket(p MicPacket, now time.Time) error {
	if now.Sub(m.lastPacketAt) > micConcealedFor {
		m.concealed = 0
	}
	m.lastPacketAt = now
	pcm := m.decoder.decode(p)
	if len(pcm) == 0 {
		return nil
	}
	gap, keep := m.timeline.place(p, len(pcm))
	m.update(func(s *MicStats) {
		s.Packets++
		if !keep {
			s.Late++
		}
		if gap > 0 {
			s.Lost += uint64((gap + len(pcm) - 1) / len(pcm))
		}
	})
	if !keep {
		return nil
	}
	queued, err := m.queued(now)
	if err != nil {
		return err
	}
	if !m.listening(now) {
		return nil
	}
	if m.latency.skip(queued + gap) {
		m.update(func(s *MicStats) { s.Skipped++ })
		return nil
	}
	c := min(m.concealed, gap)
	gap -= c
	m.concealed -= c
	c = min(m.concealed, len(pcm))
	pcm = pcm[c:]
	m.concealed -= c
	m.refreshGain(now)
	applyGain(pcm, m.gain)
	if gap > 0 {
		if err := m.write(m.silence[:min(gap, len(m.silence))], now); err != nil {
			return err
		}
		queued += gap
	}
	direction := m.latency.stretch(queued)
	m.scratch = m.stretch.apply(m.scratch, pcm, direction)
	m.update(func(s *MicStats) {
		switch change := len(m.scratch) - len(pcm); {
		case change < 0:
			s.Dropped += uint64(-change)
		case change > 0:
			s.Inserted += uint64(change)
		}
	})
	m.latency.decay(now)
	return m.write(m.scratch, now)
}

func (m *Microphone) tick(now time.Time) error {
	queued, err := m.queued(now)
	if err != nil {
		return err
	}
	listening := m.listening(now)
	switch {
	case !listening && !m.idle:
		if err := m.restart(now); err != nil {
			return err
		}
		m.idle = true
		queued = m.lastQueued
	case listening:
		m.idle = false
		fill := 0
		switch {
		case now.Sub(m.lastPacketAt) > micConcealedFor && queued < m.latency.target-micBand:
			fill = m.latency.target - queued
		case queued < micGuard:
			fill = micGuard + micPeriodFrames - queued
		}
		if fill > 0 {
			if err := m.write(m.silence[:fill], now); err != nil {
				return err
			}
			m.concealed += fill
			queued = m.lastQueued
		}
	}
	m.refreshGain(now)
	m.update(func(s *MicStats) {
		s.QueuedMs = queued * 1000 / MicSampleRate
		s.TargetMs = m.latency.target * 1000 / MicSampleRate
		s.HostListening = listening
	})
	return nil
}

func (m *Microphone) refreshGain(now time.Time) {
	if now.Sub(m.gainReadAt) < micGainInterval {
		return
	}
	m.gainReadAt = now
	g, ok := m.out.HostGain()
	if !ok {
		m.gain = 32768
		return
	}
	m.gain = gainQ15(g)
	m.update(func(s *MicStats) {
		s.Muted = g.Muted
		s.VolumeDB = g.VolumeDB
	})
}
