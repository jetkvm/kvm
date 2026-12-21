package kvm

import (
	"bytes"
	"crypto/des"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math/bits"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jetkvm/kvm/internal/native"
	"github.com/jetkvm/kvm/internal/usbgadget"
	"github.com/jetkvm/kvm/internal/vnc"
	"github.com/jetkvm/kvm/internal/websecure"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

func setupVNCTest(t *testing.T) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port := listener.Addr().(*net.TCPAddr).Port
	require.NoError(t, listener.Close())

	previousConfig, previousPath, previousPort := config, configPath, vncPort
	previousStore, previousSigner, previousNative := certStore, certSigner, nativeInstance
	nativeInstance = &native.EmptyNativeInterface{}
	defaults := getDefaultConfig()
	config = &defaults
	configPath = filepath.Join(t.TempDir(), "kvm_config.json")
	vncPort = port
	certStore = websecure.NewCertStore(t.TempDir(), websecureLogger)
	certSigner = websecure.NewSelfSigner(certStore, websecureLogger, webSecureSelfSignedDefaultDomain,
		webSecureSelfSignedOrganization, webSecureSelfSignedOU, webSecureSelfSignedCAName)
	t.Cleanup(func() {
		vncMu.Lock()
		stopVNCLocked()
		vncError.Store(nil)
		vncMu.Unlock()
		config, configPath, vncPort = previousConfig, previousPath, previousPort
		certStore, certSigner, nativeInstance = previousStore, previousSigner, previousNative
	})
}

func vncSignIn(t *testing.T, password string) net.Conn {
	t.Helper()
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", vncPort), 2*time.Second)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	require.NoError(t, conn.SetDeadline(time.Now().Add(5*time.Second)))
	read := func(n int) []byte {
		data := make([]byte, n)
		_, err := io.ReadFull(conn, data)
		require.NoError(t, err)
		return data
	}
	read(12)
	_, err = conn.Write([]byte("RFB 003.008\n"))
	require.NoError(t, err)
	types := read(int(read(1)[0]))
	require.Contains(t, types, byte(2))
	_, err = conn.Write([]byte{2})
	require.NoError(t, err)

	var key [8]byte
	copy(key[:], password)
	for i := range key {
		key[i] = bits.Reverse8(key[i])
	}
	block, err := des.NewCipher(key[:])
	require.NoError(t, err)
	challenge := read(16)
	block.Encrypt(challenge[:8], challenge[:8])
	block.Encrypt(challenge[8:], challenge[8:])
	_, err = conn.Write(challenge)
	require.NoError(t, err)
	require.Equal(t, []byte{0, 0, 0, 0}, read(4))
	_, err = conn.Write([]byte{1})
	require.NoError(t, err)
	init := read(24)
	read(int(binary.BigEndian.Uint32(init[20:])))
	return conn
}

func requireClosedByServer(t *testing.T, conn net.Conn) {
	t.Helper()
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(3*time.Second)))
	_, err := io.Copy(io.Discard, conn)
	require.NotErrorIs(t, err, os.ErrDeadlineExceeded, "the viewer is still connected")
}

func vncGreeting(t *testing.T) (string, error) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", vncPort), 2*time.Second)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	require.NoError(t, conn.SetDeadline(time.Now().Add(2*time.Second)))
	greeting := make([]byte, 12)
	_, err = io.ReadFull(conn, greeting)
	return string(greeting), err
}

func savedVNCConfig(t *testing.T) (enabled bool, password string) {
	t.Helper()
	data, err := os.ReadFile(configPath)
	require.NoError(t, err)
	var saved struct {
		Enabled  bool   `json:"vnc_enabled"`
		Password string `json:"vnc_password"`
	}
	require.NoError(t, json.Unmarshal(data, &saved))
	return saved.Enabled, saved.Password
}

func TestVNCNeedsACredentialToTurnOn(t *testing.T) {
	setupVNCTest(t)

	state, err := rpcSetVNCEnabled(true)
	require.ErrorIs(t, err, errVNCNeedsPassword)
	require.False(t, state.Enabled)
	_, err = vncGreeting(t)
	require.Error(t, err, "nothing must listen on the VNC port")

	_, err = rpcSetVNCPassword("s3cret!!")
	require.NoError(t, err)
	state, err = rpcSetVNCEnabled(true)
	require.NoError(t, err)
	require.True(t, state.Enabled)
	require.True(t, state.VNCPassword)
	require.False(t, state.DevicePassword)
	greeting, err := vncGreeting(t)
	require.NoError(t, err)
	require.Equal(t, "RFB 003.008\n", greeting)
	enabled, password := savedVNCConfig(t)
	require.True(t, enabled)
	require.Equal(t, "s3cret!!", password)
}

func TestVNCPasswordForm(t *testing.T) {
	setupVNCTest(t)
	_, err := rpcSetVNCPassword("before")
	require.NoError(t, err)

	for name, password := range map[string]string{
		"nine characters":   "123456789",
		"not ASCII":         "pässwort",
		"control character": "pass\tword"[:8],
		"delete character":  "pass\x7f",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := rpcSetVNCPassword(password)
			require.ErrorIs(t, err, errVNCPasswordForm)
			require.Equal(t, "before", config.VNCPassword)
		})
	}

	_, err = rpcSetVNCPassword("a b~!8ch")
	require.NoError(t, err)
	require.Equal(t, "a b~!8ch", config.VNCPassword)
}

func TestVNCTurnsOffWhenTheLastCredentialGoes(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("VNC password removed", func(t *testing.T) {
		setupVNCTest(t)
		_, err := rpcSetVNCPassword("s3cret!!")
		require.NoError(t, err)
		_, err = rpcSetVNCEnabled(true)
		require.NoError(t, err)

		state, err := rpcSetVNCPassword("")
		require.NoError(t, err)
		require.False(t, state.Enabled)
		_, err = vncGreeting(t)
		require.Error(t, err, "the VNC port must be closed")
		enabled, password := savedVNCConfig(t)
		require.False(t, enabled)
		require.Empty(t, password)
	})

	t.Run("device password removed", func(t *testing.T) {
		setupVNCTest(t)
		hashed, err := bcrypt.GenerateFromPassword([]byte("device-password"), bcrypt.MinCost)
		require.NoError(t, err)
		config.HashedPassword = string(hashed)
		config.LocalAuthMode = "password"
		_, err = rpcSetVNCEnabled(true)
		require.NoError(t, err)
		_, err = vncGreeting(t)
		require.NoError(t, err)

		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodDelete, "/auth/local-password",
			bytes.NewBufferString(`{"password":"device-password"}`))
		c.Request.Header.Set("Content-Type", "application/json")
		handleDeletePassword(c)
		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())

		require.False(t, rpcGetVNCState().Enabled)
		_, err = vncGreeting(t)
		require.Error(t, err, "the VNC port must be closed")
		enabled, _ := savedVNCConfig(t)
		require.False(t, enabled)
	})

	t.Run("device password removed, VNC password stays", func(t *testing.T) {
		setupVNCTest(t)
		hashed, err := bcrypt.GenerateFromPassword([]byte("device-password"), bcrypt.MinCost)
		require.NoError(t, err)
		config.HashedPassword = string(hashed)
		config.LocalAuthMode = "password"
		_, err = rpcSetVNCPassword("s3cret!!")
		require.NoError(t, err)
		_, err = rpcSetVNCEnabled(true)
		require.NoError(t, err)

		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodDelete, "/auth/local-password",
			bytes.NewBufferString(`{"password":"device-password"}`))
		c.Request.Header.Set("Content-Type", "application/json")
		handleDeletePassword(c)
		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())

		state := rpcGetVNCState()
		require.True(t, state.Enabled)
		require.False(t, state.DevicePassword)
		greeting, err := vncGreeting(t)
		require.NoError(t, err)
		require.Equal(t, "RFB 003.008\n", greeting)
	})
}

func TestVNCReportsAPortThatIsTaken(t *testing.T) {
	setupVNCTest(t)
	taken, err := net.Listen("tcp", fmt.Sprintf(":%d", vncPort))
	require.NoError(t, err)
	defer taken.Close()
	_, err = rpcSetVNCPassword("s3cret!!")
	require.NoError(t, err)

	state, err := rpcSetVNCEnabled(true)
	require.Error(t, err)
	require.True(t, state.Enabled)
	require.Contains(t, state.Error, "address already in use")

	require.NoError(t, taken.Close())
	state, err = rpcSetVNCEnabled(true)
	require.NoError(t, err)
	require.Empty(t, state.Error)
	greeting, err := vncGreeting(t)
	require.NoError(t, err)
	require.Equal(t, "RFB 003.008\n", greeting)
}

func TestVNCStaysOnWhenThePasswordRemovalIsNotSaved(t *testing.T) {
	setupVNCTest(t)
	_, err := rpcSetVNCPassword("s3cret!!")
	require.NoError(t, err)
	_, err = rpcSetVNCEnabled(true)
	require.NoError(t, err)

	blocker := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(blocker, nil, 0o600))
	configPath = filepath.Join(blocker, "kvm_config.json")

	state, err := rpcSetVNCPassword("")
	require.Error(t, err)
	require.True(t, state.Enabled)
	require.True(t, state.VNCPassword)
	greeting, err := vncGreeting(t)
	require.NoError(t, err)
	require.Equal(t, "RFB 003.008\n", greeting)
}

func TestDisplayStaysAdvertisedForAVNCViewer(t *testing.T) {
	setupVNCTest(t)
	config.HideDisplayWhenIdle = true
	t.Cleanup(func() { vncVideoHeld.Store(false) })

	require.False(t, shouldAdvertiseHostDisplayLocked())
	vncVideoHeld.Store(true)
	require.True(t, shouldAdvertiseHostDisplayLocked())
}

func TestVNCPasswordChangeDisconnectsViewersThatUsedIt(t *testing.T) {
	setupVNCTest(t)
	_, err := rpcSetVNCPassword("s3cret!!")
	require.NoError(t, err)
	_, err = rpcSetVNCEnabled(true)
	require.NoError(t, err)
	viewer := vncSignIn(t, "s3cret!!")
	require.Eventually(t, func() bool { return len(rpcGetVNCState().Viewers) == 1 }, 2*time.Second, 10*time.Millisecond)

	_, err = rpcSetVNCPassword("s3cret!!")
	require.NoError(t, err)
	require.Len(t, rpcGetVNCState().Viewers, 1, "the same password again must keep the viewer")

	_, err = rpcSetVNCPassword("newpass1")
	require.NoError(t, err)
	requireClosedByServer(t, viewer)
	vncSignIn(t, "newpass1")
}

func TestVNCCertificateNamesComeFromTheDevice(t *testing.T) {
	own := []string{"localhost", "jetkvm", "jetkvm.local", "kvm.tailnet.example."}
	for name, want := range map[string]string{
		"jetkvm.local":         "jetkvm.local",
		"JetKVM.Local.":        "jetkvm.local",
		"kvm.tailnet.example":  "kvm.tailnet.example",
		"attacker-1.example":   "",
		"192.168.1.50":         "",
		"jetkvm.local.evil.io": "",
		"":                     "",
	} {
		require.Equal(t, want, vncServerName(name, own), "server name %q", name)
	}
}

func vncViewerRequest(t *testing.T, conn net.Conn, encodings ...int32) {
	t.Helper()
	if len(encodings) > 0 {
		require.NoError(t, binary.Write(conn, binary.BigEndian, struct {
			Kind  uint8
			_     uint8
			Count uint16
		}{2, 0, uint16(len(encodings))}))
		require.NoError(t, binary.Write(conn, binary.BigEndian, encodings))
	}
	_, err := conn.Write([]byte{3, 1, 0, 0, 0, 0, 0xff, 0xff, 0xff, 0xff})
	require.NoError(t, err)
}

type vncRectangle struct {
	encoding int32
	data     []byte
}

func vncViewerUpdate(t *testing.T, conn net.Conn) []vncRectangle {
	t.Helper()
	var header struct {
		Kind  uint8
		_     uint8
		Count uint16
	}
	require.NoError(t, binary.Read(conn, binary.BigEndian, &header))
	require.Equal(t, uint8(0), header.Kind)
	var rectangles []vncRectangle
	for range header.Count {
		var rectangle struct {
			X, Y, Width, Height uint16
			Encoding            int32
		}
		require.NoError(t, binary.Read(conn, binary.BigEndian, &rectangle))
		size := uint32(1)
		switch rectangle.Encoding {
		case 0:
			size = uint32(rectangle.Width) * uint32(rectangle.Height) * 4
		case 50:
			var lengthAndFlags [2]uint32
			require.NoError(t, binary.Read(conn, binary.BigEndian, &lengthAndFlags))
			size = lengthAndFlags[0]
		}
		data := make([]byte, size)
		_, err := io.ReadFull(conn, data)
		require.NoError(t, err)
		rectangles = append(rectangles, vncRectangle{rectangle.Encoding, data})
	}
	return rectangles
}

func TestHostLEDChangeReachesAViewerFromTheGadgetCallback(t *testing.T) {
	setupVNCTest(t)
	previousGadget := gadget
	gadget = nil
	t.Cleanup(func() { gadget = previousGadget })
	_, err := rpcSetVNCPassword("s3cret!!")
	require.NoError(t, err)
	_, err = rpcSetVNCEnabled(true)
	require.NoError(t, err)
	viewer := vncSignIn(t, "s3cret!!")

	const ledState = -261
	vncViewerRequest(t, viewer, ledState)
	require.Contains(t, vncViewerUpdate(t, viewer), vncRectangle{ledState, []byte{0}})

	vncViewerRequest(t, viewer)
	keyboardStateChanged(usbgadget.KeyboardState{CapsLock: true, NumLock: true})
	require.Equal(t, []vncRectangle{{ledState, []byte{vncLEDCapsLock | vncLEDNumLock}}}, vncViewerUpdate(t, viewer))
}

func TestFramesOfAnotherCodecDoNotReachH264Viewers(t *testing.T) {
	setupVNCTest(t)
	previousState, previousCodec := lastVideoState, nativeVideoCodec.Load()
	t.Cleanup(func() {
		vncScreenMu.Lock()
		defer vncScreenMu.Unlock()
		lastVideoState = previousState
		nativeVideoCodec.Store(previousCodec)
	})
	lastVideoState = native.VideoState{Ready: true, Width: 64, Height: 64}
	nativeVideoCodec.Store(videoCodecH264)
	_, err := rpcSetVNCPassword("s3cret!!")
	require.NoError(t, err)
	_, err = rpcSetVNCEnabled(true)
	require.NoError(t, err)
	viewer := vncSignIn(t, "s3cret!!")
	require.Eventually(t, func() bool { return len(rpcGetVNCState().Viewers) == 1 }, 2*time.Second, 10*time.Millisecond)

	const h264 = 50
	vncViewerRequest(t, viewer, h264)
	require.Eventually(t, func() bool { return rpcGetVNCState().Viewers[0].Mode == vnc.ModeH264 }, 2*time.Second, 10*time.Millisecond)

	otherCodec := []byte{0, 0, 0, 1, 0x67, 0xaa, 0, 0, 0, 1, 0x65, 0xaa}
	keyframe := []byte{0, 0, 0, 1, 0x67, 0x64, 0, 0, 0, 1, 0x65, 0x88}
	vncPushVideo(otherCodec, native.VideoCodecH265)
	vncPushVideo(keyframe, native.VideoCodecH264)

	require.Equal(t, []vncRectangle{{h264, keyframe}}, vncViewerUpdate(t, viewer))

	lateFrame := []byte{0, 0, 0, 1, 0x02, 0x01, 0xbb}
	nextKeyframe := []byte{0, 0, 0, 1, 0x67, 0x64, 0, 0, 0, 1, 0x65, 0x99}
	keyframeRequested := make(chan struct{}, 1)
	previousSend := hardwareKeyframes.send
	hardwareKeyframes.send = func() error {
		keyframeRequested <- struct{}{}
		return nil
	}
	t.Cleanup(func() { hardwareKeyframes.send = previousSend })
	vncScreenMu.Lock()
	defer vncScreenMu.Unlock()
	videoPauseMu.Lock()
	setNativeVideoCodecLocked(native.VideoCodecH265)
	setNativeVideoCodecLocked(native.VideoCodecH264)
	videoPauseMu.Unlock()
	vncPushVideo(lateFrame, native.VideoCodecH264)
	vncPushVideo(nextKeyframe, native.VideoCodecH264)
	vncViewerRequest(t, viewer)
	require.Equal(t, []vncRectangle{{h264, nextKeyframe}}, vncViewerUpdate(t, viewer),
		"a frame from before two codec changes must not follow the last H.264 frame")
	select {
	case <-keyframeRequested:
	case <-time.After(5 * time.Second):
		t.Fatal("the viewer that lost its place in the stream did not ask for a keyframe")
	}
}

type jpegStreamNative struct {
	native.EmptyNativeInterface
	mu     sync.Mutex
	stream native.JPEGStream
}

func (n *jpegStreamNative) VideoSetJPEGStream(stream native.JPEGStream) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.stream = stream
	return nil
}

// rate gives the frame rate of the JPEG stream, or 0 while the stream is off.
func (n *jpegStreamNative) rate() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	if !n.stream.Enabled {
		return 0
	}
	return n.stream.FPS
}

func TestWebSessionLowersTheVNCStreamRate(t *testing.T) {
	setupVNCTest(t)
	encoder := &jpegStreamNative{}
	nativeInstance = encoder
	previousState := lastVideoState
	activeSessionsMutex.Lock()
	previousSessions := actionSessions
	actionSessions = 0
	activeSessionsMutex.Unlock()
	t.Cleanup(func() {
		vncScreenMu.Lock()
		lastVideoState = previousState
		vncScreenMu.Unlock()
		activeSessionsMutex.Lock()
		actionSessions = previousSessions
		activeSessionsMutex.Unlock()
	})
	lastVideoState = native.VideoState{Ready: true, Width: 64, Height: 64}
	_, err := rpcSetVNCPassword("s3cret!!")
	require.NoError(t, err)
	_, err = rpcSetVNCEnabled(true)
	require.NoError(t, err)

	const tight, quality = 7, -26
	wantRate := func(want int, why string) {
		t.Helper()
		require.Eventually(t, func() bool { return encoder.rate() == want }, 2*time.Second, 5*time.Millisecond,
			"%s: the JPEG stream runs at %d fps, want %d", why, encoder.rate(), want)
	}
	vncViewerRequest(t, vncSignIn(t, "s3cret!!"), tight, quality)
	wantRate(60, "one viewer and no web session")

	incrActiveSessions()
	wantRate(25, "a web session started")
	decrActiveSessions()
	wantRate(60, "the web session ended")

	// A server that starts during a web session has the limit from its start,
	// and the end of the session reaches that server.
	incrActiveSessions()
	_, err = rpcSetVNCEnabled(false)
	require.NoError(t, err)
	wantRate(0, "VNC is off")
	_, err = rpcSetVNCEnabled(true)
	require.NoError(t, err)
	vncViewerRequest(t, vncSignIn(t, "s3cret!!"), tight, quality)
	wantRate(25, "VNC started during a web session")
	decrActiveSessions()
	wantRate(60, "the web session ended after the VNC start")
}

func TestAVNCPointerMoveAloneDoesNotHoldTokenInput(t *testing.T) {
	previous := lastHumanInput.Load()
	lastHumanInput.Store(nil)
	t.Cleanup(func() { lastHumanInput.Store(previous) })

	vncInput{}.Pointer(10, 10, 0)
	require.Nil(t, lastHumanInput.Load(), "a pointer move with no button down must not start the hold")

	vncInput{}.Pointer(10, 10, 1)
	pressed := lastHumanInput.Load()
	require.NotNil(t, pressed, "a button press starts the hold")

	vncInput{}.Pointer(11, 10, 0)
	require.NotSame(t, pressed, lastHumanInput.Load(), "a move during the hold extends it")
}

func TestALateSessionEndKeepsTheCodecOfTheNextSession(t *testing.T) {
	setupVNCTest(t)
	previousCodec := nativeVideoCodec.Load()
	vncVideoHeld.Store(true)
	nativeVideoCodec.Store(int32(native.VideoCodecH265))
	sessions := incrActiveSessions()
	t.Cleanup(func() {
		for ; sessions > 0; sessions-- {
			decrActiveSessions()
		}
		vncVideoHeld.Store(false)
		nativeVideoCodec.Store(previousCodec)
	})

	// The end of the old session runs after an H.265 session has connected.
	onLastSessionDisconnected()
	require.Equal(t, int32(native.VideoCodecH265), nativeVideoCodec.Load(),
		"the session that replaced the old one keeps its codec")

	sessions = decrActiveSessions()
	onLastSessionDisconnected()
	require.Equal(t, int32(videoCodecH264), nativeVideoCodec.Load(),
		"with no web session, the viewers get H.264 again")
}
