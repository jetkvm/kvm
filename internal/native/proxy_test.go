package native

import (
	"bytes"
	"encoding/binary"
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

func TestHandleVideoFrame(t *testing.T) {
	type frame struct {
		payload string
		pts     time.Duration
	}
	for _, tc := range []struct {
		name    string
		skipped []byte
	}{
		{"oversized", bytes.Repeat([]byte{0xff}, maxFrameSize+1)},
		{"empty", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []frame
			logger := zerolog.Nop()
			proxy := NativeProxy{
				logger: &logger,
				options: &nativeProxyOptions{
					OnVideoFrameReceived: func(payload []byte, pts time.Duration, _ int) {
						got = append(got, frame{string(payload), pts})
					},
				},
			}

			reader, writer := net.Pipe()
			defer reader.Close()
			defer writer.Close()
			deadline := time.Now().Add(5 * time.Second)
			if err := writer.SetWriteDeadline(deadline); err != nil {
				t.Fatal(err)
			}
			done := make(chan struct{})
			go func() {
				proxy.handleVideoFrame(reader, proxy.retainVideoRing())
				close(done)
			}()

			writeFrame := func(payload []byte, pts uint64) {
				t.Helper()
				var header [videoFrameHeaderSize]byte
				binary.LittleEndian.PutUint32(header[:4], uint32(len(payload)))
				binary.LittleEndian.PutUint64(header[4:12], pts)
				header[12] = videoFrameKindH264
				if _, err := writer.Write(header[:]); err != nil {
					t.Fatal(err)
				}
				if len(payload) > 0 {
					if _, err := writer.Write(payload); err != nil {
						t.Fatal(err)
					}
				}
			}
			writeFrame([]byte("first"), 123)
			writeFrame(tc.skipped, 456)
			writeFrame([]byte("last"), 5_000_000_789)
			writer.Close()

			select {
			case <-done:
			case <-time.After(time.Until(deadline)):
				t.Fatal("timed out waiting for handleVideoFrame to return")
			}
			if len(got) != 2 {
				t.Fatalf("got %d callbacks, want 2", len(got))
			}
			want := []frame{{"first", 123 * time.Microsecond}, {"last", 5_000_000_789 * time.Microsecond}}
			for i := range want {
				if got[i] != want[i] {
					t.Errorf("callback %d: got %v, want %v", i, got[i], want[i])
				}
			}
		})
	}
}
