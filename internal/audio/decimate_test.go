package audio

import (
	"math"
	"math/rand/v2"
	"testing"
)

// stereoTone returns capture frame number frame of a 48 kHz stereo sine.
func stereoTone(hz, amplitude float64, frame int) []int16 {
	pcm := make([]int16, CaptureFrameSize*CaptureChannels)
	for i := range CaptureFrameSize {
		n := frame*CaptureFrameSize + i
		v := int16(amplitude * math.Sin(2*math.Pi*hz*float64(n)/CaptureSampleRate))
		pcm[2*i], pcm[2*i+1] = v, v
	}
	return pcm
}

// goertzel returns the amplitude of the hz component of x sampled at fs.
func goertzel(x []int16, hz, fs float64) float64 {
	c := 2 * math.Cos(2*math.Pi*hz/fs)
	var s1, s2 float64
	for _, v := range x {
		s1, s2 = float64(v)+c*s1-s2, s1
	}
	p := s1*s1 + s2*s2 - c*s1*s2
	return 2 * math.Sqrt(max(p, 0)) / float64(len(x))
}

type captureCodec struct {
	name       string
	sampleRate float64
	// roundTrip encodes one capture frame and returns the decoded mono audio.
	roundTrip func() func(pcm []int16) []int16
}

var captureCodecs = []captureCodec{
	{"G722", G722InputSampleRate, func() func([]int16) []int16 {
		enc, dec := newCaptureEncoder(), NewG722Decoder()
		return func(pcm []int16) []int16 {
			code := enc.encodeG722(pcm)
			out := make([]int16, 2*len(code))
			return out[:dec.Decode(out, code)]
		}
	}},
	{"PCMU", 8000, func() func([]int16) []int16 {
		enc := newCaptureEncoder()
		return func(pcm []int16) []int16 {
			code := enc.encodePCMU(pcm)
			out := make([]int16, len(code))
			for i, b := range code {
				out[i] = PCMUToLinear(b)
			}
			return out
		}
	}},
}

// levelDB sends a 1 s tone through codec and returns the decoded amplitude at
// atHz relative to amplitude, in dB. The first 100 ms are skipped so filter and
// codec state have settled.
func levelDB(codec captureCodec, toneHz, atHz, amplitude float64) float64 {
	roundTrip := codec.roundTrip()
	var out []int16
	for frame := range 50 {
		decoded := roundTrip(stereoTone(toneHz, amplitude, frame))
		if frame >= 5 {
			out = append(out, decoded...)
		}
	}
	return 20 * math.Log10(max(goertzel(out, atHz, codec.sampleRate)/amplitude, 1e-15))
}

func TestCaptureEncoderFrameSizes(t *testing.T) {
	enc := newCaptureEncoder()
	pcm := stereoTone(1000, 12000, 0)
	if n := len(enc.encodeG722(pcm)); n != G722EncodedFrameSize {
		t.Errorf("G.722 payload = %d bytes, want %d", n, G722EncodedFrameSize)
	}
	if n := len(enc.encodePCMU(pcm)); n != PCMUFrameSize {
		t.Errorf("PCMU payload = %d bytes, want %d", n, PCMUFrameSize)
	}
}

// Tones at or above the codec's Nyquist frequency must not fold back into the
// band, including tones just above it that alias to the top of the band.
func TestCaptureAliasRejection(t *testing.T) {
	const maxAliasDB = -50
	tones := map[string]struct {
		named []float64
		// Every step Hz from the codec Nyquist up to sweepTo, covering the
		// filter's transition band.
		step, sweepTo float64
	}{
		"G722": {[]float64{8050, 8500, 8750, 9000, 10000, 12000, 14000}, 50, 10000},
		"PCMU": {[]float64{4025, 4250, 4475, 5000, 6000, 7000, 10000}, 25, 5000},
	}
	for _, codec := range captureCodecs {
		aliasDB := func(hz float64) (alias, got float64) {
			alias = math.Abs(math.Remainder(hz, codec.sampleRate))
			return alias, levelDB(codec, hz, alias, 12000)
		}
		tc := tones[codec.name]
		for _, hz := range tc.named {
			alias, got := aliasDB(hz)
			t.Logf("%s %5.0f Hz -> alias at %4.0f Hz: %7.1f dB", codec.name, hz, alias, got)
			if got > maxAliasDB {
				t.Errorf("%s: %.0f Hz aliases to %.0f Hz at %.1f dB, want <= %d dB", codec.name, hz, alias, got, maxAliasDB)
			}
		}

		worst, worstHz, failed := math.Inf(-1), 0.0, 0
		for hz := codec.sampleRate / 2; hz <= tc.sweepTo; hz += tc.step {
			_, got := aliasDB(hz)
			if got > maxAliasDB {
				failed++
			}
			if got > worst {
				worst, worstHz = got, hz
			}
		}
		t.Logf("%s: worst alias %.1f dB (tone %.0f Hz), tones %.0f-%.0f Hz every %.0f Hz", codec.name, worst, worstHz, codec.sampleRate/2, tc.sweepTo, tc.step)
		if failed > 0 {
			t.Errorf("%s: %d swept tones alias above %d dB, worst %.1f dB at %.0f Hz", codec.name, failed, maxAliasDB, worst, worstHz)
		}
	}
}

// Ahead of the codec (whose quantizer hides small aliases, e.g. PCMU rounds
// them to zero), every tone from the output Nyquist up must land at least
// 50 dB down.
func TestDecimatorStopband(t *testing.T) {
	const maxAliasDB = -50
	cases := []struct {
		name string
		d    func(*captureEncoder) *decimator
		fs   float64
	}{
		{"G722", func(e *captureEncoder) *decimator { return e.to16k }, G722InputSampleRate},
		{"PCMU", func(e *captureEncoder) *decimator { return e.to8k }, 8000},
	}
	for _, tc := range cases {
		worst, worstHz := math.Inf(-1), 0.0
		for hz := tc.fs / 2; hz < CaptureSampleRate/2; hz += 25 {
			d := tc.d(newCaptureEncoder())
			var out []int16
			dst := make([]int16, CaptureFrameSize/d.factor)
			for frame := range 20 {
				decimated := d.decimate(dst, stereoTone(hz, 12000, frame))
				if frame >= 2 {
					out = append(out, decimated...)
				}
			}
			alias := math.Abs(math.Remainder(hz, tc.fs))
			if got := 20 * math.Log10(max(goertzel(out, alias, tc.fs)/12000, 1e-15)); got > worst {
				worst, worstHz = got, hz
			}
		}
		t.Logf("%s: worst alias %.1f dB (tone %.0f Hz), tones %.0f-%d Hz every 25 Hz", tc.name, worst, worstHz, tc.fs/2, CaptureSampleRate/2)
		if worst > maxAliasDB {
			t.Errorf("%s: %.0f Hz aliases at %.1f dB, want <= %d dB", tc.name, worstHz, worst, maxAliasDB)
		}
	}
}

// The anti-alias filter must not dull the band the codec carries.
func TestCapturePassband(t *testing.T) {
	cases := []struct {
		codec        captureCodec
		hz           float64
		minDB, maxDB float64
	}{
		{captureCodecs[0], 1000, -0.5, 0.5},
		{captureCodecs[0], 6000, -1, 0.5},
		{captureCodecs[0], 6500, -1, 0.5},
		{captureCodecs[0], 7000, -3, 0.5},
		{captureCodecs[1], 1000, -0.5, 0.5},
		{captureCodecs[1], 3000, -1, 0.5},
		{captureCodecs[1], 3400, -1, 0.5},
	}
	for _, tc := range cases {
		got := levelDB(tc.codec, tc.hz, tc.hz, 12000)
		t.Logf("%s %4.0f Hz: %+.2f dB", tc.codec.name, tc.hz, got)
		if got < tc.minDB || got > tc.maxDB {
			t.Errorf("%s: %.0f Hz passes at %+.2f dB, want [%+.1f, %+.1f] dB", tc.codec.name, tc.hz, got, tc.minDB, tc.maxDB)
		}
	}
}

func TestDecimatorTaps(t *testing.T) {
	enc := newCaptureEncoder()
	for name, d := range map[string]*decimator{"G722": enc.to16k, "PCMU": enc.to8k} {
		if len(d.taps)%2 != 0 {
			t.Errorf("%s: %d taps; decimate folds the taps in pairs and needs an even count", name, len(d.taps))
		}
		var sum, abs int32
		for k, tap := range d.taps {
			sum += tap
			abs += max(tap, -tap)
			if mirror := d.taps[len(d.taps)-1-k]; tap != mirror {
				t.Errorf("%s: tap %d = %d, mirror = %d; filter is not linear-phase", name, k, tap, mirror)
			}
		}
		if sum != 1<<decimateTapBits {
			t.Errorf("%s: taps sum to %d, want %d (unity DC gain)", name, sum, 1<<decimateTapBits)
		}
		// The int32 accumulator holds sum(|tap|) * 2^15 at full scale.
		if abs >= 1<<16 {
			t.Errorf("%s: sum(|taps|) = %d can overflow the int32 accumulator", name, abs)
		}
	}
}

// Filtering frame by frame must equal filtering the whole signal at once, and
// full-scale input must saturate instead of wrapping.
func TestDecimatorFrameContinuity(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	const frames = 20
	pcm := make([]int16, frames*CaptureFrameSize*CaptureChannels)
	for i := range pcm {
		switch {
		case i < len(pcm)/4:
			pcm[i] = int16(rng.IntN(1 << 16))
		case i < len(pcm)/2:
			// Full-scale 1 kHz square wave. The filter's overshoot on each
			// edge exceeds int16, so the output must clip.
			if (i/2/24)%2 == 0 {
				pcm[i] = math.MaxInt16
			} else {
				pcm[i] = math.MinInt16
			}
		default:
			pcm[i] = int16(rng.NormFloat64() * 4000)
		}
	}

	enc := newCaptureEncoder()
	for name, d := range map[string]*decimator{"G722": enc.to16k, "PCMU": enc.to8k} {
		factor := d.factor
		// Reference: zero history followed by the whole downmixed signal.
		mono := make([]int64, len(d.taps)-1, len(d.taps)-1+len(pcm)/2)
		for i := 0; i < len(pcm); i += 2 {
			mono = append(mono, (int64(pcm[i])+int64(pcm[i+1]))/2)
		}
		var want []int16
		clipped := 0
		for o := 0; o+len(d.taps) <= len(mono); o += factor {
			var acc int64
			for k, tap := range d.taps {
				acc += int64(tap) * mono[o+k]
			}
			v := (acc + 1<<(decimateTapBits-1)) >> decimateTapBits
			if v < math.MinInt16 || v > math.MaxInt16 {
				clipped++
			}
			want = append(want, int16(min(max(v, math.MinInt16), math.MaxInt16)))
		}
		if clipped == 0 {
			t.Errorf("%s: no reference sample clipped; the saturation path is untested", name)
		}

		var got []int16
		dst := make([]int16, CaptureFrameSize/factor)
		frameLen := CaptureFrameSize * CaptureChannels
		for f := range frames {
			got = append(got, d.decimate(dst, pcm[f*frameLen:(f+1)*frameLen])...)
		}

		if len(got) != len(want) {
			t.Fatalf("%s: %d samples, want %d", name, len(got), len(want))
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("%s: sample %d (frame %d) = %d, want %d", name, i, i/(CaptureFrameSize/factor), got[i], want[i])
			}
		}
	}
}

func benchmarkCaptureEncode(b *testing.B, encode func(*captureEncoder, []int16) []byte) {
	enc := newCaptureEncoder()
	pcm := stereoTone(1000, 12000, 0)
	b.ReportAllocs()
	for b.Loop() {
		encode(enc, pcm)
	}
}

func BenchmarkCaptureEncodeG722(b *testing.B) {
	benchmarkCaptureEncode(b, (*captureEncoder).encodeG722)
}

func BenchmarkCaptureEncodePCMU(b *testing.B) {
	benchmarkCaptureEncode(b, (*captureEncoder).encodePCMU)
}
