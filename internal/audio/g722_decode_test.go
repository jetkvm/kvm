package audio

import (
	"math"
	"testing"
)

func tone(n int, hz, amplitude float64) []int16 {
	pcm := make([]int16, n)
	for i := range pcm {
		pcm[i] = int16(math.Sin(float64(i)*2*math.Pi*hz/G722InputSampleRate) * amplitude)
	}
	return pcm
}

func g722RoundTrip(pcm []int16) []int16 {
	enc := NewG722Encoder()
	dec := NewG722Decoder()
	out := make([]int16, 0, len(pcm))
	code := make([]byte, G722EncodedFrameSize)
	frame := make([]int16, G722InputFrameSize)
	for i := 0; i+G722InputFrameSize <= len(pcm); i += G722InputFrameSize {
		n := enc.Encode(code, pcm[i:i+G722InputFrameSize])
		m := dec.Decode(frame, code[:n])
		out = append(out, frame[:m]...)
	}
	return out
}

func bestSNR(ref, got []int16, skip int) float64 {
	best := math.Inf(-1)
	for lag := 0; lag < 64; lag++ {
		var signal, noise float64
		for i := skip; i+lag < len(got) && i < len(ref); i++ {
			s := float64(ref[i])
			e := float64(got[i+lag]) - s
			signal += s * s
			noise += e * e
		}
		if snr := 10 * math.Log10(signal/noise); snr > best {
			best = snr
		}
	}
	return best
}

func TestG722DecoderReconstructsTones(t *testing.T) {
	cases := []struct {
		hz     float64
		minSNR float64
	}{
		{300, 55},
		{1000, 42},
		{3000, 36},
		{5500, 20},
	}
	for _, tc := range cases {
		ref := tone(G722InputSampleRate, tc.hz, 10000)
		got := g722RoundTrip(ref)
		if snr := bestSNR(ref, got, 1600); snr < tc.minSNR {
			t.Errorf("%.0f Hz: SNR %.1f dB, want at least %.0f dB", tc.hz, snr, tc.minSNR)
		} else {
			t.Logf("%.0f Hz: SNR %.1f dB", tc.hz, snr)
		}
	}
}

func TestG722DecoderSilence(t *testing.T) {
	got := g722RoundTrip(make([]int16, G722InputSampleRate/10))
	for i, s := range got {
		if s > 8 || s < -8 {
			t.Fatalf("sample %d of decoded silence is %d", i, s)
		}
	}
}

func TestG722DecoderFullScaleDoesNotWrap(t *testing.T) {
	ref := make([]int16, G722InputSampleRate/2)
	for i := range ref {
		if (i/20)%2 == 0 {
			ref[i] = math.MaxInt16
		} else {
			ref[i] = math.MinInt16
		}
	}
	got := g722RoundTrip(ref)
	if snr := bestSNR(ref, got, 1600); snr < 10 {
		t.Fatalf("full-scale square wave: SNR %.1f dB", snr)
	}
}

func TestG722DecoderOutputLength(t *testing.T) {
	dec := NewG722Decoder()
	dst := make([]int16, 2*G722EncodedFrameSize)
	if n := dec.Decode(dst, make([]byte, G722EncodedFrameSize)); n != 2*G722EncodedFrameSize {
		t.Fatalf("decoded %d samples from %d bytes", n, G722EncodedFrameSize)
	}
	if n := dec.Decode(dst[:5], make([]byte, G722EncodedFrameSize)); n != 4 {
		t.Fatalf("decoded %d samples into a 5-sample buffer, want 4", n)
	}
}

func TestPCMUToLinearMatchesG711(t *testing.T) {
	for code, want := range map[byte]int16{0xFF: 0, 0x7F: 0, 0x00: -32124, 0x80: 32124, 0xEF: 132, 0x6F: -132} {
		if got := PCMUToLinear(code); got != want {
			t.Errorf("PCMUToLinear(%#02x) = %d, want %d", code, got, want)
		}
	}
}

func TestLinearToPCMUKeepsEveryLevel(t *testing.T) {
	for c := range 256 {
		code, want := byte(c), byte(c)
		if code == 0x7F {
			want = 0xFF
		}
		if got := LinearToPCMU(PCMUToLinear(code)); got != want {
			t.Errorf("level %#02x (%d) encodes as %#02x, want %#02x", code, PCMUToLinear(code), got, want)
		}
	}
}

func TestLinearToPCMUMatchesG711(t *testing.T) {
	for sample, want := range map[int16]byte{0: 0xFF, -1: 0x7F, math.MaxInt16: 0x80, math.MinInt16: 0x00, 132: 0xEF, -133: 0x6F} {
		if got := LinearToPCMU(sample); got != want {
			t.Errorf("LinearToPCMU(%d) = %#02x, want %#02x", sample, got, want)
		}
	}
}

func BenchmarkG722Decode(b *testing.B) {
	enc := NewG722Encoder()
	code := make([]byte, G722EncodedFrameSize)
	enc.Encode(code, tone(G722InputFrameSize, 1000, 10000))
	dec := NewG722Decoder()
	dst := make([]int16, G722InputFrameSize)
	b.SetBytes(G722EncodedFrameSize)
	for b.Loop() {
		dec.Decode(dst, code)
	}
}
