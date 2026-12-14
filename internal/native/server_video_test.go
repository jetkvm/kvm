//go:build unix

package native

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"os"
	"syscall"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

func videoSocketPair(tb testing.TB) (net.Conn, net.Conn) {
	tb.Helper()
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		tb.Fatal(err)
	}
	tx := os.NewFile(uintptr(fds[0]), "video-tx")
	rx := os.NewFile(uintptr(fds[1]), "video-rx")
	defer tx.Close()
	defer rx.Close()

	reader, err := net.FileConn(rx)
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { reader.Close() })
	writer, err := net.FileConn(tx)
	if err != nil {
		tb.Fatal(err)
	}
	return writer, reader
}

func TestVideoFrameWire(t *testing.T) {
	large := make([]byte, 200<<10)
	for i := range large {
		large[i] = byte(i)
	}
	frames := []struct {
		data   []byte
		pts    time.Duration
		wantUS uint64
	}{
		{[]byte{0xa1}, 1999 * time.Nanosecond, 1},
		{large, (1<<32+17)*time.Microsecond + 750*time.Nanosecond, 1<<32 + 17},
		{[]byte{0xb2, 0xc3, 0xd4}, (1<<33 + 29) * time.Microsecond, 1<<33 + 29},
	}
	wireSize := videoFrameHeaderSize * len(frames)
	for _, frame := range frames {
		wireSize += len(frame.data)
	}
	wire := make([]byte, wireSize)
	tx, rx := videoSocketPair(t)
	deadline := time.Now().Add(5 * time.Second)
	if err := tx.SetWriteDeadline(deadline); err != nil {
		tx.Close()
		t.Fatal(err)
	}
	if err := rx.SetReadDeadline(deadline); err != nil {
		tx.Close()
		t.Fatal(err)
	}
	done := make(chan error)
	go func() {
		_, err := io.ReadFull(rx, wire)
		done <- err
	}()

	logger := zerolog.Nop()
	write := newVideoFrameWriter(tx, &logger)
	for _, frame := range frames {
		write(videoFrameKindH264, frame.data, frame.pts)
	}
	if err := tx.Close(); err != nil {
		t.Error(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	for i, frame := range frames {
		if got := binary.LittleEndian.Uint32(wire[:4]); got != uint32(len(frame.data)) {
			t.Fatalf("frame %d: length %d, want %d", i, got, len(frame.data))
		}
		if got := binary.LittleEndian.Uint64(wire[4:12]); got != frame.wantUS {
			t.Fatalf("frame %d: PTS %d us, want %d", i, got, frame.wantUS)
		}
		if wire[12] != videoFrameKindH264 {
			t.Fatalf("frame %d: kind %d, want %d", i, wire[12], videoFrameKindH264)
		}
		end := videoFrameHeaderSize + len(frame.data)
		if !bytes.Equal(wire[videoFrameHeaderSize:end], frame.data) {
			t.Fatalf("frame %d: payload mismatch", i)
		}
		wire = wire[end:]
	}
	var extra [1]byte
	if n, err := rx.Read(extra[:]); n != 0 || err != io.EOF {
		t.Fatalf("trailing read: got (%d, %v), want (0, EOF)", n, err)
	}
}

func BenchmarkVideoFrameWrite(b *testing.B) {
	for _, kib := range []int{8, 200} {
		b.Run(fmt.Sprintf("%dKiB", kib), func(b *testing.B) {
			tx, rx := videoSocketPair(b)
			logger := zerolog.Nop()
			write := newVideoFrameWriter(tx, &logger)
			frame := make([]byte, kib<<10)
			buf := make([]byte, videoFrameHeaderSize+len(frame))
			done := make(chan int64)
			go func() {
				var total int64
				for {
					n, err := io.ReadFull(rx, buf)
					total += int64(n)
					if err != nil {
						if err != io.EOF {
							b.Error(err)
						}
						done <- total
						return
					}
				}
			}()

			b.SetBytes(int64(len(frame)))
			b.ReportAllocs()
			var pts time.Duration
			for b.Loop() {
				write(videoFrameKindH264, frame, pts)
				pts += 33 * time.Millisecond
			}
			if err := tx.Close(); err != nil {
				b.Error(err)
			}
			if got, want := <-done, int64(b.N)*int64(len(buf)); got != want {
				b.Fatalf("received %d bytes, want %d", got, want)
			}
		})
	}
}
