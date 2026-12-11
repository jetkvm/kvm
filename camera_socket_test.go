package kvm

import (
	"bytes"
	"context"
	"encoding/binary"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/pion/webrtc/v4"
)

func cameraSocketURL(t *testing.T) string {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET(cameraSocketPath, handleCameraSocket)
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)
	return "ws" + strings.TrimPrefix(srv.URL, "http") + cameraSocketPath
}

func shareCamera(t *testing.T, maxSize int) (owner *webrtc.DataChannel, token string) {
	t.Helper()
	owner = &webrtc.DataChannel{}
	camera.attach(owner)
	camera.mu.Lock()
	camera.stream.MaxSize = maxSize
	token = camera.socket.token
	camera.mu.Unlock()
	t.Cleanup(func() {
		camera.detach(owner)
		camera.mu.Lock()
		camera.stream = cameraStreamMessage{}
		camera.mu.Unlock()
	})
	return owner, token
}

func testContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func openCameraSocket(t *testing.T, ctx context.Context, url, token string) *websocket.Conn {
	t.Helper()
	c, _, err := websocket.Dial(ctx, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.CloseNow() })
	if err := c.Write(ctx, websocket.MessageText, []byte(token)); err != nil {
		t.Fatal(err)
	}
	return c
}

func sendCameraFrame(t *testing.T, ctx context.Context, c *websocket.Conn, chunks ...[]byte) uint32 {
	t.Helper()
	for _, part := range chunks {
		if err := c.Write(ctx, websocket.MessageBinary, part); err != nil {
			t.Fatal(err)
		}
	}
	typ, ack, err := c.Read(ctx)
	if err != nil {
		t.Fatalf("no acknowledgement: %v", err)
	}
	if typ != websocket.MessageBinary || len(ack) != 6 {
		t.Fatalf("acknowledgement is %v with %d bytes, want 6 binary bytes", typ, len(ack))
	}
	return binary.LittleEndian.Uint32(ack)
}

func TestCameraSocketAcknowledgesEachFrame(t *testing.T) {
	url := cameraSocketURL(t)
	_, token := shareCamera(t, 6)
	ctx := testContext(t)
	c := openCameraSocket(t, ctx, url, token)

	if got := sendCameraFrame(t, ctx, c, chunk(false, []byte("abc")), chunk(true, []byte("def"))); got != 1 {
		t.Fatalf("first frame acknowledged as %d, want 1", got)
	}
	if got := sendCameraFrame(t, ctx, c, chunk(true, bytes.Repeat([]byte{1}, 7))); got != 2 {
		t.Fatalf("frame over the size limit acknowledged as %d, want 2", got)
	}
	if got := sendCameraFrame(t, ctx, c, chunk(true, []byte("x"))); got != 3 {
		t.Fatalf("frame after a dropped frame acknowledged as %d, want 3", got)
	}
}

func TestCameraSocketRefusesClientsThatDoNotShareTheCamera(t *testing.T) {
	url := cameraSocketURL(t)
	ctx := testContext(t)

	refused := func(name string, typ websocket.MessageType, hello string) {
		t.Helper()
		c, _, err := websocket.Dial(ctx, url, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = c.CloseNow() }()
		if err := c.Write(ctx, typ, []byte(hello)); err != nil {
			t.Fatal(err)
		}
		_, _, err = c.Read(ctx)
		if got := websocket.CloseStatus(err); got != websocket.StatusPolicyViolation {
			t.Errorf("%s: close status %v, want a policy violation", name, got)
		}
	}

	refused("nobody shares the camera", websocket.MessageText, "")

	first := &webrtc.DataChannel{}
	camera.attach(first)
	camera.mu.Lock()
	stale := camera.socket.token
	camera.mu.Unlock()
	camera.detach(first)

	_, token := shareCamera(t, 100)
	refused("wrong token", websocket.MessageText, token+"x")
	refused("token of an earlier session", websocket.MessageText, stale)
	refused("frame before the token", websocket.MessageBinary, token)
}

func TestCameraSocketEndsWithTheSharingSession(t *testing.T) {
	url := cameraSocketURL(t)
	owner, token := shareCamera(t, 100)
	ctx := testContext(t)
	c := openCameraSocket(t, ctx, url, token)
	sendCameraFrame(t, ctx, c, chunk(true, []byte("a")))

	camera.detach(owner)
	if _, _, err := c.Read(ctx); err == nil || ctx.Err() != nil {
		t.Fatalf("socket stayed open after the session stopped sharing: %v", err)
	}
}

func TestCameraSocketIsReplacedByANewerOne(t *testing.T) {
	url := cameraSocketURL(t)
	_, token := shareCamera(t, 100)
	ctx := testContext(t)
	older := openCameraSocket(t, ctx, url, token)
	sendCameraFrame(t, ctx, older, chunk(true, []byte("a")))

	newer := openCameraSocket(t, ctx, url, token)
	if got := sendCameraFrame(t, ctx, newer, chunk(true, []byte("b"))); got != 1 {
		t.Fatalf("newer socket acknowledged frame %d, want 1", got)
	}
	if _, _, err := older.Read(ctx); err == nil || ctx.Err() != nil {
		t.Fatalf("older socket stayed open: %v", err)
	}
}

func TestCameraSocketClosesOnAnOversizedMessage(t *testing.T) {
	url := cameraSocketURL(t)
	_, token := shareCamera(t, 1<<20)
	ctx := testContext(t)
	c := openCameraSocket(t, ctx, url, token)

	_ = c.Write(ctx, websocket.MessageBinary, make([]byte, cameraSocketChunkLimit+1))
	if _, _, err := c.Read(ctx); err == nil || ctx.Err() != nil {
		t.Fatalf("socket stayed open after a message over the chunk limit: %v", err)
	}
}
