package kvm

import (
	"testing"
	"time"

	"github.com/jetkvm/kvm/internal/audio"
	"github.com/pion/webrtc/v4"
)

func TestMicrophoneGoesToAnotherTrackAfterItsOwnerIsIdle(t *testing.T) {
	mic := &audio.Microphone{}
	s := micService{mic: mic}
	first, second := new(webrtc.TrackRemote), new(webrtc.TrackRemote)
	start := time.Unix(100, 0)
	steps := []struct {
		name  string
		track *webrtc.TrackRemote
		after time.Duration
		gets  bool
	}{
		{"first track", first, 0, true},
		{"second track while the first sends", second, 400 * time.Millisecond, false},
		{"first track again", first, 450 * time.Millisecond, true},
		{"second track 450 ms after the first sent", second, 900 * time.Millisecond, false},
		{"second track 500 ms after the first sent", second, 950 * time.Millisecond, true},
		{"first track after the hand-over", first, time.Second, false},
	}
	for _, step := range steps {
		if got := s.accept(step.track, start.Add(step.after)) == mic; got != step.gets {
			t.Fatalf("%s: gets the microphone %v, want %v", step.name, got, step.gets)
		}
	}
	s.release(second)
	if s.accept(first, start.Add(time.Second+time.Millisecond)) != mic {
		t.Fatal("first track did not get the microphone after the owner ended")
	}
}
