package kvm

import (
	"bytes"
	"crypto/rand"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"testing/iotest"
	"time"

	"github.com/gin-gonic/gin"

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
			written, err := upload.receive(body, func() {})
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

func startTestUpload(t *testing.T, size int64) (upload pendingUpload, url string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.POST("/storage/upload", handleUploadHttp)
	server := httptest.NewServer(router)
	t.Cleanup(server.Close)

	upload = newTestUpload(t)
	upload.Size = size
	id := t.Name()
	pendingUploadsMutex.Lock()
	pendingUploads[id] = upload
	pendingUploadsMutex.Unlock()
	return upload, server.URL + "/storage/upload?uploadId=" + id
}

func TestUploadAnswersWhenTheStorageFailsAndTheBrowserPauses(t *testing.T) {
	upload, url := startTestUpload(t, 1<<30)
	_ = upload.File.Close()

	body, browser := io.Pipe()
	defer browser.Close()
	go func() { _, _ = browser.Write(make([]byte, uploadBufferSize+1)) }()

	client := http.Client{Timeout: 5 * time.Second}
	response, err := client.Post(url, "application/octet-stream", body)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", response.StatusCode, http.StatusInternalServerError)
	}
}

func TestUploadOfAnotherSizeIsAnError(t *testing.T) {
	for _, sent := range []int{999, 1001} {
		_, url := startTestUpload(t, 1000)
		response, err := http.Post(url, "application/octet-stream", bytes.NewReader(make([]byte, sent)))
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusBadRequest {
			t.Fatalf("status for %d bytes = %d, want %d", sent, response.StatusCode, http.StatusBadRequest)
		}
	}
}
