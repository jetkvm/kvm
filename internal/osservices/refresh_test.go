package osservices

import "testing"

func TestDisplayRefreshFollowsTheSender(t *testing.T) {
	for _, tc := range []struct {
		name          string
		width, height uint32
		senderFPS     uint32
		want          bool
	}{
		{"fast sender", 1920, 1080, 120, true},
		{"60 fps sender", 1920, 1080, 60, false},
		{"2160p", 3840, 2160, 120, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settings := settings1080p()
			settings.Width, settings.Height = tc.width, tc.height
			h := videoOpen(t, settings)
			h.registerVideo(3840, 2160, tc.senderFPS)
			if h.v.presentFast != tc.want {
				t.Fatalf("fast display: %v, want %v", h.v.presentFast, tc.want)
			}
		})
	}
}
