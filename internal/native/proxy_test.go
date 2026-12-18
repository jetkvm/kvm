package native

import (
	"bytes"
	"encoding/binary"
	"fmt"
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
	if maxDiscardSize != 6220800 {
		t.Errorf("maxDiscardSize = %d, want 6220800 (2*maxFrameSize)", maxDiscardSize)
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
			if string(payload) != "first" {
				t.Errorf("first frame: got %d bytes at %v, want first", len(payload), pts)
			}
		case 2:
			if len(payload) != 3110400 || pts != 123*time.Microsecond {
				t.Errorf("capped frame: got %d bytes at %v, want 3110400 bytes at 123us", len(payload), pts)
			}
			if !bytes.HasPrefix(payload, []byte("head")) || !bytes.HasSuffix(payload, []byte("tail")) {
				t.Error("capped frame: missing head or tail pattern")
			}
		case 3:
			if string(payload) != "last" {
				t.Errorf("last frame: got %d bytes at %v, want last", len(payload), pts)
			}
		default:
			t.Errorf("unexpected callback %d: %d bytes at %v", calls, len(payload), pts)
		}
	})
	// A small frame first, so the buffer has to grow to the cap.
	writeVideoFrame(t, writer, []byte("first"), 1)
	writeVideoFrame(t, writer, exact, 123)
	writeVideoFrame(t, writer, oversized, 456)
	writeVideoFrame(t, writer, []byte("last"), 5_000_000_789)
	writer.Close()
	wait()
	if calls != 3 {
		t.Fatalf("got %d callbacks, want 3", calls)
	}
}

func TestHandleVideoFrameCorruptLength(t *testing.T) {
	// Long enough that draining instead of closing would hang past wait().
	setDiscardTimeout(t, time.Minute)
	for _, size := range []uint32{maxDiscardSize + 1, 0xffffffff} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			writer, wait := startFirstFrame(t)
			writeVideoHeader(t, writer, size, 456)
			// Keep the writer open: the header alone must cause the reader to close.
			wait()
			expectClosed(t, writer)
		})
	}
}

func TestHandleVideoFrameDiscardInterrupted(t *testing.T) {
	setDiscardTimeout(t, 50*time.Millisecond)
	for _, tc := range []struct {
		name  string
		close bool
	}{
		{"stalled", false},
		{"eof", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writer, wait := startFirstFrame(t)
			writeVideoHeader(t, writer, maxFrameSize+1, 456)
			if _, err := writer.Write(make([]byte, 1024)); err != nil {
				t.Fatal(err)
			}
			if tc.close {
				writer.Close()
				wait()
				return
			}
			wait()
			expectClosed(t, writer)
		})
	}
}

func TestHandleVideoFrameDiscardClearsDeadline(t *testing.T) {
	timeout := 100 * time.Millisecond
	setDiscardTimeout(t, timeout)
	var got []string
	writer, wait := startVideoFrames(t, func(payload []byte, pts time.Duration) {
		got = append(got, string(payload))
	})
	writeVideoFrame(t, writer, make([]byte, maxFrameSize+1), 456)
	// Idle past the discard timeout: the next header read must not inherit it.
	time.Sleep(2 * timeout)
	writeVideoFrame(t, writer, []byte("last"), 789)
	writer.Close()
	wait()
	if len(got) != 1 || got[0] != "last" {
		t.Fatalf("got %q, want [last]", got)
	}
}

func setDiscardTimeout(t *testing.T, d time.Duration) {
	old := videoFrameDiscardTimeout
	videoFrameDiscardTimeout = d
	t.Cleanup(func() { videoFrameDiscardTimeout = old })
}

// startFirstFrame delivers one frame and fails the test on any further callback.
func startFirstFrame(t *testing.T) (net.Conn, func()) {
	t.Helper()
	calls := 0
	writer, wait := startVideoFrames(t, func(payload []byte, pts time.Duration) {
		calls++
		if calls != 1 || string(payload) != "first" || pts != 123*time.Microsecond {
			t.Errorf("callback %d: got %q at %v, want first at 123us once", calls, payload, pts)
		}
	})
	writeVideoFrame(t, writer, []byte("first"), 123)
	return writer, func() {
		t.Helper()
		wait()
		if calls != 1 {
			t.Fatalf("got %d callbacks, want 1", calls)
		}
	}
}

func expectClosed(t *testing.T, writer net.Conn) {
	t.Helper()
	var b [1]byte
	if _, err := writer.Read(b[:]); err != io.EOF {
		t.Errorf("read after close: got %v, want EOF", err)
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
