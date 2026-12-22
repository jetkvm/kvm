package kvm

import (
	"bytes"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"testing/iotest"

	"github.com/jetkvm/kvm/internal/sync"
)

func newTestUpload(t *testing.T) pendingUpload {
	t.Helper()
	file, err := os.Create(filepath.Join(t.TempDir(), "image"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	return pendingUpload{File: file, writeLock: &sync.Mutex{}}
}

func TestInterruptedUploadKeepsTheReceivedBytes(t *testing.T) {
	data := make([]byte, 3*uploadBufferSize+123)
	_, _ = rand.Read(data)
	for name, interruption := range map[string]error{"complete": io.EOF, "interrupted": io.ErrUnexpectedEOF} {
		t.Run(name, func(t *testing.T) {
			upload := newTestUpload(t)
			body := io.MultiReader(iotest.HalfReader(bytes.NewReader(data)), iotest.ErrReader(interruption))
			written, err := upload.receive(body)
			if interruption == io.EOF {
				interruption = nil
			}
			if !errors.Is(err, interruption) || written != int64(len(data)) {
				t.Fatalf("receive = %d, %v, want %d, %v", written, err, len(data), interruption)
			}
			got, err := os.ReadFile(upload.File.Name())
			if err != nil || !bytes.Equal(got, data) {
				t.Fatalf("the file has %d bytes that differ from the upload (%v)", len(got), err)
			}
		})
	}
}

func TestUploadStopsWhenTheStorageFails(t *testing.T) {
	upload := newTestUpload(t)
	_ = upload.File.Close()
	endless := iotest.DataErrReader(io.LimitReader(rand.Reader, 1<<40))
	if written, err := upload.receive(endless); written != 0 || !errors.Is(err, os.ErrClosed) {
		t.Fatalf("receive = %d, %v, want 0, %v", written, err, os.ErrClosed)
	}
}
