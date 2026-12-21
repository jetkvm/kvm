package native

import (
	"net"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

func TestVideoFramesKeepTheirCodecOnTheWayToTheApp(t *testing.T) {
	type received struct {
		kind string
		data string
		pts  time.Duration
	}
	frames := make(chan received, 3)
	logger := zerolog.Nop()
	proxy := &NativeProxy{logger: &logger, options: &nativeProxyOptions{
		OnVideoFrameReceived: func(frame []byte, pts time.Duration, codec int) {
			frames <- received{map[int]string{VideoCodecH264: "h264", VideoCodecH265: "h265"}[codec], string(frame), pts}
		},
		OnJPEGFrameReceived: func(frame []byte, pts time.Duration) {
			frames <- received{"jpeg", string(frame), pts}
		},
	}}
	app, process := net.Pipe()
	go proxy.handleVideoFrame(app, proxy.retainVideoRing())
	t.Cleanup(func() { _ = process.Close() })

	sent := []received{
		{"h265", "first", 10 * time.Millisecond},
		{"h264", "second", 20 * time.Millisecond},
		{"jpeg", "third", 30 * time.Millisecond},
	}
	kinds := map[string]byte{"h264": videoFrameKind(VideoCodecH264), "h265": videoFrameKind(VideoCodecH265), "jpeg": videoFrameKindJPEG}
	for _, frame := range sent {
		if err := writeVideoFrame(process, kinds[frame.kind], []byte(frame.data), frame.pts); err != nil {
			t.Fatal(err)
		}
		select {
		case got := <-frames:
			if got != frame {
				t.Errorf("frame arrived as %+v, want %+v", got, frame)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("frame %+v did not arrive", frame)
		}
	}
}
