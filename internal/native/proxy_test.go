package native

import (
	"bytes"
	"encoding/binary"
	"net"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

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
					OnVideoFrameReceived: func(payload []byte, pts time.Duration) {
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
				proxy.handleVideoFrame(reader)
				close(done)
			}()

			writeFrame := func(payload []byte, pts uint64) {
				t.Helper()
				var header [12]byte
				binary.LittleEndian.PutUint32(header[:4], uint32(len(payload)))
				binary.LittleEndian.PutUint64(header[4:], pts)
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
