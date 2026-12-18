package audio

import "math"

// Anti-alias filters for the capture downsampler. Averaging the 3 (G.722) or 6
// (PCMU) source samples behind each output sample is a box-car whose stopband
// is only ~13 dB down at best, so 48 kHz content above the target Nyquist
// folds back into the band as audible tones. The Kaiser-windowed sinc filters
// below keep every alias at least 50 dB under the signal.
const (
	g722DecimateTaps   = 48
	g722DecimateCutoff = 7000.0
	g722DecimateBeta   = 6.0

	pcmuDecimateTaps   = 120
	pcmuDecimateCutoff = 3800.0
	pcmuDecimateBeta   = 6.0
)

// decimator downmixes 48 kHz interleaved stereo to mono, low-pass filters it
// and keeps every factor-th sample. The filter is only evaluated at the kept
// samples. History carries across calls, so consecutive frames are filtered as
// one continuous signal.
type decimator struct {
	factor int
	taps   []int32 // Q15, sum is exactly 1<<15 (unity DC gain)
	buf    []int32 // len(taps)-1 history samples, then the current frame's mono samples
}

func newDecimator(factor, numTaps int, cutoffHz, kaiserBeta float64) *decimator {
	fc := cutoffHz / CaptureSampleRate
	coef := make([]float64, numTaps)
	var sum float64
	for k := range coef {
		x := float64(k) - float64(numTaps-1)/2
		sinc := 2 * fc
		if x != 0 {
			sinc = math.Sin(2*math.Pi*fc*x) / (math.Pi * x)
		}
		r := 2*float64(k)/float64(numTaps-1) - 1
		coef[k] = sinc * besselI0(kaiserBeta*math.Sqrt(1-r*r)) / besselI0(kaiserBeta)
		sum += coef[k]
	}

	taps := make([]int32, numTaps)
	var qsum int32
	for k, c := range coef {
		taps[k] = int32(math.Round(c / sum * (1 << 15)))
		qsum += taps[k]
	}
	// Put the rounding residue on the center tap(s) so DC passes unchanged.
	// With an even tap count the taps pair up, so the residue splits evenly
	// and the filter stays symmetric (linear phase).
	residue := 1<<15 - qsum
	taps[numTaps/2] += residue / 2
	taps[(numTaps-1)/2] += residue - residue/2

	return &decimator{
		factor: factor,
		taps:   taps,
		buf:    make([]int32, numTaps-1, numTaps-1+CaptureFrameSize),
	}
}

// decimate filters one frame of interleaved stereo pcm into dst and returns
// dst[:len(pcm)/2/factor]. dst must hold that many samples.
func (d *decimator) decimate(dst, pcm []int16) []int16 {
	n := len(d.taps)
	buf := d.buf[:n-1]
	for i := 0; i+1 < len(pcm); i += 2 {
		buf = append(buf, (int32(pcm[i])+int32(pcm[i+1]))/2)
	}

	// The taps are symmetric and even in number, so each multiply covers the
	// pair of samples mirrored around the window center.
	half := d.taps[:n/2]
	dst = dst[:(len(buf)-(n-1))/d.factor]
	for i := range dst {
		// The window ends at the newest input sample this output represents.
		// sum(|taps|) < 2^16 and |sample| <= 2^15, so the int32 sum can't overflow.
		window := buf[i*d.factor : i*d.factor+n]
		early, late := window[:len(half)], window[len(window)-len(half):]
		var acc int32
		for k, t := range half {
			acc += t * (early[k] + late[len(late)-1-k])
		}
		dst[i] = int16(min(max((acc+1<<14)>>15, math.MinInt16), math.MaxInt16))
	}

	d.buf = buf[:copy(buf, buf[len(buf)-(n-1):])]
	return dst
}
