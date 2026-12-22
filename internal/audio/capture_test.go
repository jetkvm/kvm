package audio

import (
	"math"
	"os"
	"path/filepath"
	"testing"
)

func TestResolveALSACaptureDevice(t *testing.T) {
	dir := t.TempDir()

	// Create card0 (UAC1Gadget) and card2 (tc358743)
	if err := os.MkdirAll(filepath.Join(dir, "card0"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "card0", "id"), []byte("UAC1Gadget\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "card2"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "card2", "id"), []byte("tc358743\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Non-card entry should be ignored
	if err := os.MkdirAll(filepath.Join(dir, "pcmC0D0c"), 0o755); err != nil {
		t.Fatal(err)
	}

	got := ResolveALSACaptureDevice(dir, "tc358743", "/dev/snd/pcmC0D0c")
	if got != "/dev/snd/pcmC2D0c" {
		t.Fatalf("expected /dev/snd/pcmC2D0c, got %s", got)
	}

	fallback := ResolveALSACaptureDevice(dir, "nonexistent", "/dev/snd/pcmC0D0c")
	if fallback != "/dev/snd/pcmC0D0c" {
		t.Fatalf("expected fallback /dev/snd/pcmC0D0c, got %s", fallback)
	}

	missingDir := ResolveALSACaptureDevice(filepath.Join(dir, "missing"), "tc358743", "/dev/snd/pcmC0D0c")
	if missingDir != "/dev/snd/pcmC0D0c" {
		t.Fatalf("expected fallback on missing dir, got %s", missingDir)
	}
}

func TestClampAndApplyGainDB(t *testing.T) {
	if got := ClampGainDB(math.NaN()); got != 0 {
		t.Fatalf("expected NaN to clamp to 0, got %v", got)
	}
	if got := ClampGainDB(50); got != MaxGainDB {
		t.Fatalf("expected 50 to clamp to %v, got %v", MaxGainDB, got)
	}
	if got := ClampGainDB(-50); got != MinGainDB {
		t.Fatalf("expected -50 to clamp to %v, got %v", MinGainDB, got)
	}

	// 0 dB is a no-op
	samples := []int16{0, 1000, -1000, 32767, -32768}
	ApplyGainDB(samples, 0)
	if samples[1] != 1000 || samples[2] != -1000 {
		t.Fatalf("expected 0 dB to leave samples unchanged, got %v", samples)
	}

	// +20 dB (10x) clips safely to int16 bounds
	clip := []int16{1000, -1000, 6000, -6000}
	ApplyGainDB(clip, 20)
	if clip[0] != 10000 || clip[1] != -10000 {
		t.Fatalf("expected +20 dB 10x scaling, got %v", clip[:2])
	}
	if clip[2] != math.MaxInt16 || clip[3] != math.MinInt16 {
		t.Fatalf("expected saturation to [%d, %d], got [%d, %d]", math.MinInt16, math.MaxInt16, clip[3], clip[2])
	}
}

func TestPCMEncoderFrameSizes(t *testing.T) {
	for _, rate := range SupportedCaptureRates {
		enc := newPCMEncoderWithRate(rate)
		expectedFrames := FrameSizeForRate(rate)
		if len(enc.pcm16) != expectedFrames*CaptureChannels {
			t.Fatalf("rate %d: expected %d samples, got %d", rate, expectedFrames*CaptureChannels, len(enc.pcm16))
		}
		for i := range enc.pcm16 {
			enc.pcm16[i] = int16((i % 64) * 100)
		}

		pcmu, err := enc.encode(CodecPCMU)
		if err != nil {
			t.Fatalf("rate %d encode PCMU failed: %v", rate, err)
		}
		if len(pcmu) != PCMUFrameSize {
			t.Fatalf("rate %d: expected PCMU frame size %d, got %d", rate, PCMUFrameSize, len(pcmu))
		}

		g722, err := enc.encode(CodecG722)
		if err != nil {
			t.Fatalf("rate %d encode G722 failed: %v", rate, err)
		}
		if len(g722) != G722EncodedFrameSize {
			t.Fatalf("rate %d: expected G722 frame size %d, got %d", rate, G722EncodedFrameSize, len(g722))
		}
	}
}
