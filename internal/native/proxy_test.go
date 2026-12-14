package native

import (
	"bytes"
	"encoding/binary"
	"io"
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
	chunk := bytes.Repeat([]byte{0xff}, 32<<10)
	for _, tc := range []struct {
		name    string
		skipped []int
	}{
		{"oversized", []int{maxFrameSize + 1}},
		{"empty", []int{0}},
		{"discard limit", []int{maxDiscardSize}},
		{"oversized then empty", []int{maxFrameSize + 1, 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []frame
			writer, wait := startVideoFrames(t, func(payload []byte, pts time.Duration) {
				got = append(got, frame{string(payload), pts})
			})
			writeVideoFrame(t, writer, []byte("first"), 123)
			for _, size := range tc.skipped {
				writeVideoHeader(t, writer, uint32(size), 456)
				for size > 0 {
					n, err := writer.Write(chunk[:min(size, len(chunk))])
					if err != nil {
						t.Fatal(err)
					}
					size -= n
				}
			}
			writeVideoFrame(t, writer, []byte("last"), 5_000_000_789)
			writer.Close()
			wait()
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
	writer, wait := startVideoFrames(t, func(payload []byte, pts time.Duration) {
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
	writeVideoFrame(t, writer, exact, 123)
	writeVideoFrame(t, writer, oversized, 456)
	writeVideoFrame(t, writer, []byte("last"), 5_000_000_789)
	writer.Close()
	wait()
	if calls != 2 {
		t.Fatalf("got %d callbacks, want 2", calls)
	}
}

func TestHandleVideoFrameCorruptLength(t *testing.T) {
	calls := 0
	writer, wait := startVideoFrames(t, func(payload []byte, pts time.Duration) {
		calls++
		if string(payload) != "first" || pts != 123*time.Microsecond {
			t.Errorf("got %q at %v, want first at 123us", payload, pts)
		}
	})
	writeVideoFrame(t, writer, []byte("first"), 123)
	writeVideoHeader(t, writer, 0xffffffff, 456)
	// Keep the writer open: the header alone must cause the reader to close.
	wait()
	if calls != 1 {
		t.Fatalf("got %d callbacks, want 1", calls)
	}
	var b [1]byte
	if _, err := writer.Read(b[:]); err != io.EOF {
		t.Errorf("read after corrupt header: got %v, want EOF", err)
	}
}

func startVideoFrames(t *testing.T, onFrame func([]byte, time.Duration)) (net.Conn, func()) {
	t.Helper()
	logger := zerolog.Nop()
	proxy := NativeProxy{
		logger: &logger,
		options: &nativeProxyOptions{
			OnVideoFrameReceived: onFrame,
		},
	}

	reader, writer := net.Pipe()
	t.Cleanup(func() { reader.Close() })
	t.Cleanup(func() { writer.Close() })
	deadline := time.Now().Add(5 * time.Second)
	if err := writer.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		proxy.handleVideoFrame(reader)
		close(done)
	}()

	return writer, func() {
		t.Helper()
		select {
		case <-done:
		case <-time.After(time.Until(deadline)):
			t.Fatal("timed out waiting for handleVideoFrame to return")
		}
	}
}

func writeVideoHeader(t *testing.T, writer net.Conn, size uint32, pts uint64) {
	t.Helper()
	var header [12]byte
	binary.LittleEndian.PutUint32(header[:4], size)
	binary.LittleEndian.PutUint64(header[4:], pts)
	if _, err := writer.Write(header[:]); err != nil {
		t.Fatal(err)
	}
}

func writeVideoFrame(t *testing.T, writer net.Conn, payload []byte, pts uint64) {
	t.Helper()
	writeVideoHeader(t, writer, uint32(len(payload)), pts)
	if len(payload) > 0 {
		if _, err := writer.Write(payload); err != nil {
			t.Fatal(err)
		}
	}
}
