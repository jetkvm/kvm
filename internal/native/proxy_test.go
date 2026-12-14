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
			runVideoFrames(t, []byte("first"), tc.skipped, []byte("last"), func(payload []byte, pts time.Duration) {
				got = append(got, frame{string(payload), pts})
			})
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

func TestHandleVideoFrameCap(t *testing.T) {
	if maxFrameSize != 3110400 {
		t.Errorf("maxFrameSize = %d, want 3110400 (1920*1080*3/2)", maxFrameSize)
	}

	oversized := make([]byte, 3110401)
	exact := oversized[:3110400]
	copy(exact, "head")
	copy(exact[len(exact)-4:], "tail")

	calls := 0
	runVideoFrames(t, exact, oversized, []byte("last"), func(payload []byte, pts time.Duration) {
		calls++
		switch calls {
		case 1:
			if len(payload) != 3110400 || pts != 123*time.Microsecond {
				t.Errorf("first frame: got %d bytes at %v, want 3110400 bytes at 123us", len(payload), pts)
			}
			if !bytes.HasPrefix(payload, []byte("head")) || !bytes.HasSuffix(payload, []byte("tail")) {
				t.Error("first frame: missing head or tail pattern")
			}
		case 2:
			if string(payload) != "last" {
				t.Errorf("second frame: got %d bytes at %v, want last", len(payload), pts)
			}
		default:
			t.Errorf("unexpected callback %d: %d bytes at %v", calls, len(payload), pts)
		}
	})
	if calls != 2 {
		t.Fatalf("got %d callbacks, want 2", calls)
	}
}

func runVideoFrames(t *testing.T, first, skipped, last []byte, onFrame func([]byte, time.Duration)) {
	t.Helper()
	logger := zerolog.Nop()
	proxy := NativeProxy{
		logger: &logger,
		options: &nativeProxyOptions{
			OnVideoFrameReceived: onFrame,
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
	writeFrame(first, 123)
	writeFrame(skipped, 456)
	writeFrame(last, 5_000_000_789)
	writer.Close()

	select {
	case <-done:
	case <-time.After(time.Until(deadline)):
		t.Fatal("timed out waiting for handleVideoFrame to return")
	}
}
