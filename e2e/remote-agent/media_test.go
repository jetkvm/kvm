package main

import (
	"math"
	"testing"
)

func sine(freq, amplitude float64, n int) []float64 {
	s := make([]float64, n)
	for i := range s {
		s[i] = amplitude * math.Sin(2*math.Pi*freq*float64(i)/micRate)
	}
	return s
}

func TestAnalyzeToneFindsCleanTone(t *testing.T) {
	samples := append(make([]float64, micRate/2), sine(1000, 8000, 2*micRate)...)
	var res MicrophoneRecordResult
	analyzeTone(samples, 1000, &res)
	if res.ToneRatio < 0.95 {
		t.Errorf("tone ratio %.3f, want at least 0.95", res.ToneRatio)
	}
	if res.SilentGaps != 0 {
		t.Errorf("%d silent gaps in a continuous tone", res.SilentGaps)
	}
	if res.ToneStartMs != 500 {
		t.Errorf("tone starts at %.0f ms, want 500", res.ToneStartMs)
	}
}

func TestAnalyzeToneToleratesDrift(t *testing.T) {
	var res MicrophoneRecordResult
	analyzeTone(sine(1000*1.0005, 8000, 3*micRate), 1000, &res)
	if res.ToneRatio < 0.95 {
		t.Errorf("tone ratio %.3f with 500 ppm drift, want at least 0.95", res.ToneRatio)
	}
}

func TestAnalyzeToneCountsGaps(t *testing.T) {
	samples := sine(1000, 8000, 2*micRate)
	for i := micRate; i < micRate+micRate*30/1000; i++ {
		samples[i] = 0
	}
	var res MicrophoneRecordResult
	analyzeTone(samples, 1000, &res)
	if res.SilentGaps < 2 || res.SilentGaps > 3 {
		t.Errorf("%d silent gaps for a 30 ms dropout, want 2 or 3", res.SilentGaps)
	}
}

func TestAnalyzeToneRejectsOtherFrequency(t *testing.T) {
	samples := sine(1000, 4000, 2*micRate)
	for i, v := range sine(1400, 4000, 2*micRate) {
		samples[i] += v
	}
	var res MicrophoneRecordResult
	analyzeTone(samples, 1000, &res)
	if res.ToneRatio < 0.4 || res.ToneRatio > 0.6 {
		t.Errorf("tone ratio %.3f for an equal mix with 1400 Hz, want about 0.5", res.ToneRatio)
	}
}
