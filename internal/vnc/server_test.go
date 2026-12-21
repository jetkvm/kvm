package vnc

import (
	"bufio"
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"io"
	"math/big"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jetkvm/kvm/internal/keyboard"
	"github.com/rs/zerolog"
)

const (
	testWidth    = 256
	testHeight   = 192
	testPassword = "device password"
	testVNCKey   = "jetkvm12"
)

type fakeAuth struct {
	mu          sync.Mutex
	locked      bool
	password    string
	vncPassword string
	records     []bool
}

func (a *fakeAuth) Locked(string) bool { a.mu.Lock(); defer a.mu.Unlock(); return a.locked }
func (a *fakeAuth) HasPassword() bool  { return a.password != "" }
func (a *fakeAuth) CheckPassword(password string) bool {
	return a.password != "" && password == a.password
}
func (a *fakeAuth) VNCPassword() string { return a.vncPassword }
func (a *fakeAuth) Record(_ string, ok bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.records = append(a.records, ok)
}
func (a *fakeAuth) recorded() []bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.records)
}

type streamCall struct {
	enabled bool
	fps     int
	quality int
}

type fakeVideo struct {
	mu          sync.Mutex
	holds       int
	releases    int
	streams     []streamCall
	streamFails int
	keyframes   int
}

func (v *fakeVideo) Hold()    { v.mu.Lock(); v.holds++; v.mu.Unlock() }
func (v *fakeVideo) Release() { v.mu.Lock(); v.releases++; v.mu.Unlock() }
func (v *fakeVideo) SetJPEGStream(enabled bool, fps, quality int) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.streams = append(v.streams, streamCall{enabled, fps, quality})
	if v.streamFails > 0 {
		v.streamFails--
		return errors.New("the native process did not answer")
	}
	return nil
}
func (v *fakeVideo) RequestKeyframe() { v.mu.Lock(); v.keyframes++; v.mu.Unlock() }
func (v *fakeVideo) state() (int, int, []streamCall, int) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.holds, v.releases, slices.Clone(v.streams), v.keyframes
}

type pointerCall struct {
	x, y    int
	buttons byte
}

type fakeInput struct {
	mu       sync.Mutex
	layout   *keyboard.Layout
	reports  []Report
	pointers []pointerCall
	wheels   [][2]int8
}

func (i *fakeInput) Keyboard(modifier byte, keys []byte) {
	i.mu.Lock()
	defer i.mu.Unlock()
	report := Report{Modifier: modifier}
	copy(report.Keys[:], keys)
	i.reports = append(i.reports, report)
}
func (i *fakeInput) Pointer(x, y int, buttons byte) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.pointers = append(i.pointers, pointerCall{x, y, buttons})
}
func (i *fakeInput) Wheel(vertical, horizontal int8) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.wheels = append(i.wheels, [2]int8{vertical, horizontal})
}
func (i *fakeInput) Layout() *keyboard.Layout { return i.layout }
func (i *fakeInput) state() ([]Report, []pointerCall, [][2]int8) {
	i.mu.Lock()
	defer i.mu.Unlock()
	return slices.Clone(i.reports), slices.Clone(i.pointers), slices.Clone(i.wheels)
}

type bench struct {
	server  *Server
	auth    *fakeAuth
	video   *fakeVideo
	input   *fakeInput
	address string
	changes atomic.Int32
}

func layoutFor(t *testing.T, id string) *keyboard.Layout {
	t.Helper()
	layout, err := keyboard.GetLayout(id, keyboard.SystemWindows)
	if err != nil {
		t.Fatal(err)
	}
	return layout
}

func testCertificate(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "jetkvm.test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

func startBench(t *testing.T, auth *fakeAuth) *bench {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	logger := zerolog.Nop()
	b := &bench{
		auth:    auth,
		video:   &fakeVideo{},
		input:   &fakeInput{layout: layoutFor(t, "en-US")},
		address: listener.Addr().String(),
	}
	b.server = New(Options{
		Name:    func() string { return "JetKVM test" },
		Auth:    auth,
		TLS:     &tls.Config{Certificates: []tls.Certificate{testCertificate(t)}},
		Video:   b.video,
		Input:   b.input,
		Changed: func() { b.changes.Add(1) },
		Logger:  &logger,
	})
	b.server.SetScreen(Screen{Width: testWidth, Height: testHeight, Signal: true})
	go func() { _ = b.server.Serve(listener) }()
	t.Cleanup(func() {
		_ = listener.Close()
		b.server.Close()
	})
	return b
}

func eventually(t *testing.T, what string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out: %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

type viewer struct {
	t      *testing.T
	conn   net.Conn
	r      *bufio.Reader
	format pixelFormat
}

type received struct {
	rectangle
	data  []byte
	reset bool
}

func (b *bench) dial(t *testing.T) *viewer {
	t.Helper()
	conn, err := net.Dial("tcp", b.address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	v := &viewer{t: t, conn: conn, r: bufio.NewReader(conn), format: serverPixelFormat}
	version := v.read(12)
	if string(version) != "RFB 003.008\n" {
		t.Fatalf("server version %q", version)
	}
	v.write([]byte("RFB 003.008\n"))
	return v
}

func (v *viewer) read(n int) []byte {
	v.t.Helper()
	data := make([]byte, n)
	if _, err := io.ReadFull(v.r, data); err != nil {
		v.t.Fatalf("read %d bytes: %v", n, err)
	}
	return data
}

func (v *viewer) write(data []byte) {
	v.t.Helper()
	if _, err := v.conn.Write(data); err != nil {
		v.t.Fatalf("write: %v", err)
	}
}

func (v *viewer) send(values ...any) {
	v.t.Helper()
	var message bytes.Buffer
	for _, value := range values {
		if err := binary.Write(&message, binary.BigEndian, value); err != nil {
			v.t.Fatal(err)
		}
	}
	v.write(message.Bytes())
}

func (v *viewer) u32() uint32 { return binary.BigEndian.Uint32(v.read(4)) }

func (v *viewer) text() string { return string(v.read(int(v.u32()))) }

func (v *viewer) securityTypes() []byte {
	count := v.read(1)[0]
	return v.read(int(count))
}

func (v *viewer) answerChallenge(password string) {
	v.t.Helper()
	var challenge [16]byte
	copy(challenge[:], v.read(16))
	response, err := vncAuthResponse(password, challenge)
	if err != nil {
		v.t.Fatal(err)
	}
	v.write(response[:])
}

func (v *viewer) vencrypt(subtype uint32) []uint32 {
	v.t.Helper()
	v.write([]byte{securityVeNCrypt})
	if version := v.read(2); !bytes.Equal(version, []byte{0, 2}) {
		v.t.Fatalf("VeNCrypt version %v", version)
	}
	v.write([]byte{0, 2})
	if ack := v.read(1)[0]; ack != 0 {
		v.t.Fatalf("VeNCrypt version ack %d", ack)
	}
	offered := make([]uint32, v.read(1)[0])
	for i := range offered {
		offered[i] = v.u32()
	}
	v.send(subtype)
	if ack := v.read(1)[0]; ack != 1 {
		v.t.Fatalf("VeNCrypt subtype ack %d", ack)
	}
	secure := tls.Client(v.conn, &tls.Config{InsecureSkipVerify: true})
	if err := secure.Handshake(); err != nil {
		v.t.Fatal(err)
	}
	v.conn, v.r = secure, bufio.NewReader(secure)
	return offered
}

func (v *viewer) init() (int, int, string) {
	v.t.Helper()
	v.write([]byte{1})
	header := v.read(4)
	var format pixelFormat
	if err := binary.Read(v.r, binary.BigEndian, &format); err != nil {
		v.t.Fatal(err)
	}
	if format != serverPixelFormat {
		v.t.Fatalf("server pixel format %+v", format)
	}
	return int(binary.BigEndian.Uint16(header)), int(binary.BigEndian.Uint16(header[2:])), v.text()
}

func (b *bench) connect(t *testing.T, encodings ...int32) *viewer {
	t.Helper()
	v := b.dial(t)
	if types := v.securityTypes(); !slices.Contains(types, byte(securityVNCAuth)) {
		t.Fatalf("security types %v do not offer VNC authentication", types)
	}
	v.write([]byte{securityVNCAuth})
	v.answerChallenge(b.auth.vncPassword)
	if result := v.u32(); result != 0 {
		t.Fatalf("security result %d: %s", result, v.text())
	}
	v.init()
	if len(encodings) > 0 {
		v.setEncodings(encodings...)
	}
	return v
}

func (v *viewer) setEncodings(encodings ...int32) {
	v.send(uint8(messageSetEncodings), uint8(0), uint16(len(encodings)), encodings)
}

func (v *viewer) setPixelFormat(format pixelFormat) {
	v.format = format
	v.send(uint8(messageSetPixelFormat), [3]byte{}, format)
}

func (v *viewer) request(incremental bool) {
	flag := uint8(0)
	if incremental {
		flag = 1
	}
	v.send(uint8(messageUpdateRequest), flag, [4]uint16{0, 0, 0xffff, 0xffff})
}

func (v *viewer) key(down bool, keysym uint32) {
	flag := uint8(0)
	if down {
		flag = 1
	}
	v.send(uint8(messageKeyEvent), flag, uint16(0), keysym)
}

func (v *viewer) update() []received {
	v.t.Helper()
	header := v.read(4)
	if header[0] != 0 {
		v.t.Fatalf("server message %d is not a framebuffer update", header[0])
	}
	rectangles := make([]received, binary.BigEndian.Uint16(header[2:]))
	for i := range rectangles {
		rect := &rectangles[i]
		if err := binary.Read(v.r, binary.BigEndian, &rect.rectangle); err != nil {
			v.t.Fatal(err)
		}
		switch rect.Encoding {
		case encodingRaw:
			rect.data = v.read(int(rect.Width) * int(rect.Height) * int(v.format.BitsPerPixel/8))
		case encodingTight:
			if control := v.read(1)[0]; control != tightJPEG {
				v.t.Fatalf("Tight control byte %#x", control)
			}
			length, shift := 0, 0
			for {
				part := v.read(1)[0]
				if shift == 14 {
					length |= int(part) << shift
					break
				}
				length |= int(part&0x7f) << shift
				shift += 7
				if part&0x80 == 0 {
					break
				}
			}
			rect.data = v.read(length)
		case encodingH264:
			length, flags := v.u32(), v.u32()
			rect.reset = flags&h264ResetContext != 0
			rect.data = v.read(int(length))
		case encodingLEDState:
			rect.data = v.read(1)
		case encodingDesktopSize, encodingExtendedKey:
		default:
			v.t.Fatalf("unexpected encoding %d", rect.Encoding)
		}
	}
	return rectangles
}

func (v *viewer) closedByServer() bool {
	_ = v.conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, err := v.r.ReadByte()
	return err == io.EOF || (err != nil && !strings.Contains(err.Error(), "timeout"))
}

func picture(width, height int, background color.RGBA, patch image.Rectangle, fill color.RGBA) []byte {
	canvas := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(canvas, canvas.Bounds(), image.NewUniform(background), image.Point{}, draw.Src)
	draw.Draw(canvas, patch, image.NewUniform(fill), image.Point{}, draw.Src)
	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, canvas, &jpeg.Options{Quality: 95}); err != nil {
		panic(err)
	}
	return encoded.Bytes()
}

var (
	gray  = color.RGBA{R: 0x80, G: 0x80, B: 0x80, A: 0xff}
	red   = color.RGBA{R: 0xe0, G: 0x10, B: 0x10, A: 0xff}
	green = color.RGBA{R: 0x10, G: 0xd0, B: 0x10, A: 0xff}

	keyframeH264 = []byte{0, 0, 0, 1, 0x67, 0x64, 0, 0x28, 0, 0, 0, 1, 0x68, 0xee, 0, 0, 0, 1, 0x65, 0x88}
	deltaH264    = []byte{0, 0, 0, 1, 0x41, 0x9a, 0x02}
	nextH264     = []byte{0, 0, 0, 1, 0x41, 0x9a, 0x04, 0x11}
)

func TestVNCAuthResponseMatchesOpenSSL(t *testing.T) {
	var challenge [16]byte
	for i := range challenge {
		challenge[i] = byte(i)
	}
	for password, want := range map[string]string{
		"jetkvm12": "\x03\xeb\x11\x78\x3b\xa0\x64\x11\x66\xb3\x8f\x23\x53\x8c\xda\x70",
		"abc":      "\x9c\x22\xb4\xf2\x08\x8c\x34\x65\xa1\x56\x2c\x4b\x9d\x6e\xdb\x04",
	} {
		got, err := vncAuthResponse(password, challenge)
		if err != nil {
			t.Fatal(err)
		}
		if string(got[:]) != want {
			t.Errorf("response for %q = %x, want %x", password, got, want)
		}
	}
}

func TestVNCAuthentication(t *testing.T) {
	auth := &fakeAuth{vncPassword: testVNCKey}
	b := startBench(t, auth)

	v := b.dial(t)
	v.securityTypes()
	v.write([]byte{securityVNCAuth})
	v.answerChallenge("wrongkey")
	if result := v.u32(); result != 1 {
		t.Fatalf("wrong password gave security result %d", result)
	}
	if reason := v.text(); reason != errAuthFailed.Error() {
		t.Errorf("failure reason %q", reason)
	}

	v = b.dial(t)
	v.securityTypes()
	v.write([]byte{securityVNCAuth})
	v.answerChallenge(testVNCKey)
	if result := v.u32(); result != 0 {
		t.Fatalf("correct password gave security result %d", result)
	}
	width, height, name := v.init()
	if width != testWidth || height != testHeight || name != "JetKVM test" {
		t.Errorf("server init %dx%d %q", width, height, name)
	}
	if got := auth.recorded(); !slices.Equal(got, []bool{false}) {
		t.Errorf("recorded attempts %v: a VNC password sign-in must not clear the failures of the address", got)
	}
}

func TestDevicePasswordOverTLS(t *testing.T) {
	auth := &fakeAuth{password: testPassword}
	b := startBench(t, auth)

	v := b.dial(t)
	if types := v.securityTypes(); !slices.Equal(types, []byte{securityVeNCrypt}) {
		t.Fatalf("security types %v, want VeNCrypt only when no VNC password is set", types)
	}
	if offered := v.vencrypt(vencryptX509Plain); !slices.Equal(offered, []uint32{vencryptX509Plain}) {
		t.Fatalf("VeNCrypt subtypes %v", offered)
	}
	v.send(uint32(4), uint32(len("guess")))
	v.write([]byte("userguess"))
	if result := v.u32(); result != 1 {
		t.Fatalf("wrong device password gave security result %d", result)
	}

	v = b.dial(t)
	v.securityTypes()
	v.vencrypt(vencryptX509Plain)
	v.send(uint32(0), uint32(len(testPassword)))
	v.write([]byte(testPassword))
	if result := v.u32(); result != 0 {
		t.Fatalf("correct device password gave security result %d", result)
	}
	if width, height, _ := v.init(); width != testWidth || height != testHeight {
		t.Errorf("server init %dx%d", width, height)
	}
	eventually(t, "viewer is listed as encrypted", func() bool {
		clients := b.server.Clients()
		return len(clients) == 1 && clients[0].Encrypted
	})
	if got := auth.recorded(); !slices.Equal(got, []bool{false, true}) {
		t.Errorf("recorded attempts %v, want one failure then one success", got)
	}
}

func TestLockoutAppliesToConnectionsThatWereAlreadyOpen(t *testing.T) {
	auth := &fakeAuth{vncPassword: testVNCKey}
	b := startBench(t, auth)
	v := b.dial(t)
	v.securityTypes()
	v.write([]byte{securityVNCAuth})

	auth.mu.Lock()
	auth.locked = true
	auth.mu.Unlock()
	v.answerChallenge(testVNCKey)

	if result := v.u32(); result != 1 {
		t.Fatalf("a locked-out address signed in with security result %d", result)
	}
	if reason := v.text(); reason != errLocked.Error() {
		t.Errorf("reason %q", reason)
	}
	if got := auth.recorded(); len(got) != 0 {
		t.Errorf("recorded attempts %v, want none", got)
	}
}

func silentConnections(t *testing.T, b *bench) []net.Conn {
	t.Helper()
	silent := make([]net.Conn, maxPendingPerAddress)
	for i := range silent {
		conn, err := net.Dial("tcp", b.address)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		if _, err := io.ReadFull(conn, make([]byte, 12)); err != nil {
			t.Fatal(err)
		}
		silent[i] = conn
	}
	return silent
}

func TestOneAddressCannotHoldMoreSignInsThanViewers(t *testing.T) {
	b := startBench(t, &fakeAuth{vncPassword: testVNCKey})
	silentConnections(t, b)

	extra, err := net.Dial("tcp", b.address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = extra.Close() })
	_ = extra.SetDeadline(time.Now().Add(5 * time.Second))
	if n, err := extra.Read(make([]byte, 12)); err == nil {
		t.Fatalf("one more pending connection from the same address got %d bytes, want it closed", n)
	}
}

func TestSilentConnectionsDoNotBlockOtherViewers(t *testing.T) {
	previous := greetingTimeout
	greetingTimeout = 300 * time.Millisecond
	t.Cleanup(func() { greetingTimeout = previous })
	b := startBench(t, &fakeAuth{vncPassword: testVNCKey})
	silent := silentConnections(t, b)

	started := time.Now()
	if _, err := silent[0].Read(make([]byte, 1)); err == nil {
		t.Fatal("a silent connection got data, want it closed")
	}
	if waited := time.Since(started); waited > 2*time.Second {
		t.Fatalf("a silent connection stayed open for %v", waited)
	}
	eventually(t, "the address can connect again", func() bool {
		conn, err := net.Dial("tcp", b.address)
		if err != nil {
			return false
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(time.Second))
		_, err = io.ReadFull(conn, make([]byte, 12))
		return err == nil
	})
}

func TestOneAddressCanSignInAllViewersAtTheSameTime(t *testing.T) {
	b := startBench(t, &fakeAuth{vncPassword: testVNCKey})
	viewers := make([]*viewer, MaxClients)
	for i := range viewers {
		viewers[i] = b.dial(t)
	}
	for _, v := range viewers {
		v.securityTypes()
		v.write([]byte{securityVNCAuth})
		v.answerChallenge(testVNCKey)
		if result := v.u32(); result != 0 {
			t.Fatalf("security result %d", result)
		}
		v.init()
	}
	eventually(t, "all viewers are registered", func() bool { return len(b.server.Clients()) == MaxClients })
}

func TestDisconnectBySignInMethod(t *testing.T) {
	auth := &fakeAuth{password: testPassword, vncPassword: testVNCKey}
	b := startBench(t, auth)
	withVNCPassword := b.connect(t)
	withDevicePassword := b.dial(t)
	withDevicePassword.securityTypes()
	withDevicePassword.vencrypt(vencryptX509Plain)
	withDevicePassword.send(uint32(0), uint32(len(testPassword)))
	withDevicePassword.write([]byte(testPassword))
	if result := withDevicePassword.u32(); result != 0 {
		t.Fatalf("security result %d", result)
	}
	withDevicePassword.init()
	eventually(t, "both viewers are registered", func() bool { return len(b.server.Clients()) == 2 })

	b.server.Disconnect(true)

	if !withDevicePassword.closedByServer() {
		t.Error("the viewer that used the device password is still connected")
	}
	eventually(t, "one viewer is left", func() bool { return len(b.server.Clients()) == 1 })
	if clients := b.server.Clients(); clients[0].Encrypted {
		t.Error("the viewer that used the VNC password was disconnected")
	}
	withVNCPassword.request(false)
	b.server.PushJPEG(picture(testWidth, testHeight, gray, image.Rectangle{}, gray))
	if rectangles := withVNCPassword.update(); len(rectangles) != 1 {
		t.Errorf("the remaining viewer got %d rectangles", len(rectangles))
	}
}

func TestPasswordChangeEndsSignInsThatAreInProgress(t *testing.T) {
	auth := &fakeAuth{vncPassword: testVNCKey}
	b := startBench(t, auth)

	signedIn := b.dial(t)
	signedIn.securityTypes()
	signedIn.write([]byte{securityVNCAuth})
	signedIn.answerChallenge(testVNCKey)
	if result := signedIn.u32(); result != 0 {
		t.Fatalf("security result %d", result)
	}
	challenged := b.dial(t)
	challenged.securityTypes()
	challenged.write([]byte{securityVNCAuth})
	challenge := challenged.read(16)

	b.server.Disconnect(false)

	signedIn.write([]byte{1})
	if !signedIn.closedByServer() {
		t.Error("a viewer that signed in before the password change got a session")
	}
	response, err := vncAuthResponse(testVNCKey, [16]byte(challenge))
	if err != nil {
		t.Fatal(err)
	}
	challenged.write(response[:])
	challenged.read(4)
	challenged.write([]byte{1})
	if !challenged.closedByServer() {
		t.Error("a viewer that got its challenge before the password change got a session")
	}
	if clients := b.server.Clients(); len(clients) != 0 {
		t.Errorf("%d viewers are registered", len(clients))
	}

	after := b.connect(t)
	after.request(false)
	b.server.PushJPEG(picture(testWidth, testHeight, gray, image.Rectangle{}, gray))
	if rectangles := after.update(); len(rectangles) != 1 {
		t.Errorf("a viewer that signed in after the change got %d rectangles", len(rectangles))
	}
}

func TestSlowH264ViewerFallsBackToJPEG(t *testing.T) {
	b := startBench(t, &fakeAuth{vncPassword: testVNCKey})
	b.server.SetScreen(Screen{Width: testWidth, Height: testHeight, Signal: true, H264: true})
	v := b.connect(t, encodingH264, encodingTight, encodingQualityLow+6)
	eventually(t, "viewer is in H.264 mode", func() bool {
		clients := b.server.Clients()
		return len(clients) == 1 && clients[0].Mode == ModeH264
	})
	v.request(false)
	b.server.PushH264(keyframeH264)
	v.update()

	for range h264Overflows {
		b.server.PushH264(keyframeH264)
		for range h264QueueFrames + 1 {
			b.server.PushH264(deltaH264)
		}
	}
	_, _, _, before := b.video.state()
	time.Sleep(resyncInterval + 100*time.Millisecond)
	b.server.PushH264(deltaH264)
	if _, _, _, after := b.video.state(); after != before {
		t.Errorf("a viewer that fell back to JPEG still caused %d keyframe requests", after-before)
	}
	if clients := b.server.Clients(); len(clients) != 1 || clients[0].Mode != ModeJPEG {
		t.Fatalf("viewers %+v, want one in JPEG mode", clients)
	}
	eventually(t, "the JPEG stream is on", func() bool {
		_, _, calls, _ := b.video.state()
		return len(calls) > 0 && calls[len(calls)-1].enabled
	})

	frame := picture(testWidth, testHeight, gray, image.Rectangle{}, gray)
	b.server.PushJPEG(frame)
	v.request(true)
	rectangles := v.update()
	if len(rectangles) != 1 || rectangles[0].Encoding != encodingTight || !bytes.Equal(rectangles[0].data, frame) {
		t.Fatalf("update after the fallback %+v, want the JPEG picture", rectangles)
	}
}

func TestConnectionRefusals(t *testing.T) {
	t.Run("no credential", func(t *testing.T) {
		v := startBench(t, &fakeAuth{}).dial(t)
		if count := v.read(1)[0]; count != 0 {
			t.Fatalf("offered %d security types without a credential", count)
		}
		if reason := v.text(); reason != errNoMethod.Error() {
			t.Errorf("reason %q", reason)
		}
	})
	t.Run("locked out", func(t *testing.T) {
		auth := &fakeAuth{vncPassword: testVNCKey, locked: true}
		v := startBench(t, auth).dial(t)
		if count := v.read(1)[0]; count != 0 {
			t.Fatalf("offered %d security types to a locked-out address", count)
		}
		if reason := v.text(); reason != errLocked.Error() {
			t.Errorf("reason %q", reason)
		}
		if got := auth.recorded(); len(got) != 0 {
			t.Errorf("a refused connection was recorded as an attempt: %v", got)
		}
	})
	t.Run("viewer limit", func(t *testing.T) {
		b := startBench(t, &fakeAuth{vncPassword: testVNCKey})
		for range MaxClients {
			b.connect(t)
		}
		eventually(t, "all viewers are registered", func() bool { return len(b.server.Clients()) == MaxClients })
		v := b.dial(t)
		if count := v.read(1)[0]; count != 0 {
			t.Fatalf("offered %d security types over the viewer limit", count)
		}
		if reason := v.text(); reason != errTooManyViewers.Error() {
			t.Errorf("reason %q", reason)
		}
	})
}

func TestTightJPEGUpdates(t *testing.T) {
	b := startBench(t, &fakeAuth{vncPassword: testVNCKey})
	v := b.connect(t, encodingTight, encodingQualityLow+9)

	first := picture(testWidth, testHeight, gray, image.Rect(0, 0, 32, 32), red)
	second := picture(testWidth, testHeight, gray, image.Rect(0, 0, 32, 32), green)

	v.request(false)
	b.server.PushJPEG(first)
	rectangles := v.update()
	if len(rectangles) != 1 || rectangles[0].Encoding != encodingTight {
		t.Fatalf("update %+v, want one Tight rectangle", rectangles)
	}
	if rect := rectangles[0]; rect.Width != testWidth || rect.Height != testHeight || !bytes.Equal(rect.data, first) {
		t.Errorf("Tight rectangle %dx%d with %d bytes does not carry the pushed JPEG", rect.Width, rect.Height, len(rect.data))
	}

	published := func() uint64 {
		b.server.mu.Lock()
		defer b.server.mu.Unlock()
		return b.server.sequence
	}
	before := published()
	b.server.PushJPEG(first)
	if published() != before {
		t.Error("a picture equal to the current one was published again")
	}
	v.request(true)
	b.server.PushJPEG(second)
	if rectangles = v.update(); !bytes.Equal(rectangles[0].data, second) {
		t.Error("the changed picture did not arrive in answer to an incremental request")
	}

	v.request(false)
	if rectangles = v.update(); !bytes.Equal(rectangles[0].data, second) {
		t.Error("a full request did not send the current picture again")
	}
}

func TestJPEGStreamFollowsViewers(t *testing.T) {
	b := startBench(t, &fakeAuth{vncPassword: testVNCKey})
	v := b.connect(t, encodingTight, encodingQualityLow+9)
	eventually(t, "video is held for the viewer", func() bool {
		holds, _, _, _ := b.video.state()
		return holds == 1
	})
	if _, _, streams, _ := b.video.state(); len(streams) != 0 {
		t.Errorf("JPEG stream was set before the viewer asked for a picture: %+v", streams)
	}

	v.request(false)
	eventually(t, "JPEG stream is on", func() bool {
		_, _, streams, _ := b.video.state()
		return len(streams) > 0
	})
	if _, _, streams, _ := b.video.state(); !slices.Equal(streams, []streamCall{{true, jpegStreamFPS, qualityLevels[9]}}) {
		t.Errorf("JPEG stream calls %+v, want one call at the viewer's quality", streams)
	}

	v.setEncodings(encodingH264)
	b.server.SetScreen(Screen{Width: testWidth, Height: testHeight, Signal: true, H264: true})
	eventually(t, "JPEG stream is off when the only viewer takes H.264", func() bool {
		_, _, streams, _ := b.video.state()
		return !streams[len(streams)-1].enabled
	})

	_ = v.conn.Close()
	eventually(t, "video is released after the last viewer leaves", func() bool {
		holds, releases, _, _ := b.video.state()
		return holds == 1 && releases == 1
	})
}

func TestFailedJPEGStreamCallIsMadeAgain(t *testing.T) {
	b := startBench(t, &fakeAuth{vncPassword: testVNCKey})
	b.video.mu.Lock()
	b.video.streamFails = 1
	b.video.mu.Unlock()

	first := b.connect(t, encodingTight, encodingQualityLow+9)
	first.request(false)
	eventually(t, "the first call was made", func() bool {
		_, _, streams, _ := b.video.state()
		return len(streams) == 1
	})

	second := b.connect(t, encodingTight, encodingQualityLow+9)
	second.request(false)
	eventually(t, "the call is made again for the same demand", func() bool {
		_, _, streams, _ := b.video.state()
		return slices.Equal(streams, []streamCall{{true, jpegStreamFPS, qualityLevels[9]}, {true, jpegStreamFPS, qualityLevels[9]}})
	})
}

func TestJPEGStreamIsTurnedOffAfterAFailedCallWhenTheViewerLeaves(t *testing.T) {
	b := startBench(t, &fakeAuth{vncPassword: testVNCKey})
	b.video.mu.Lock()
	b.video.streamFails = 1
	b.video.mu.Unlock()

	v := b.connect(t, encodingTight, encodingQualityLow+9)
	v.request(false)
	eventually(t, "the call that fails was made", func() bool {
		_, _, streams, _ := b.video.state()
		return len(streams) == 1
	})
	_ = v.conn.Close()
	eventually(t, "the stream is turned off, because the failed call can have reached the encoder", func() bool {
		_, _, streams, _ := b.video.state()
		return len(streams) == 2 && !streams[1].enabled
	})
}

func TestTightViewerWith8BitPixelsGetsRawPixels(t *testing.T) {
	b := startBench(t, &fakeAuth{vncPassword: testVNCKey})
	v := b.connect(t, encodingTight, encodingQualityLow+6)
	eventually(t, "viewer is in JPEG mode", func() bool {
		clients := b.server.Clients()
		return len(clients) == 1 && clients[0].Mode == ModeJPEG
	})
	v.setPixelFormat(pixelFormat{BitsPerPixel: 8, Depth: 8, TrueColor: 1, RedMax: 7, GreenMax: 7, BlueMax: 3, GreenShift: 3, BlueShift: 6})
	eventually(t, "viewer is in raw mode", func() bool { return b.server.Clients()[0].Mode == ModeRaw })

	v.request(false)
	b.server.PushJPEG(picture(testWidth, testHeight, red, image.Rectangle{}, red))
	rectangles := v.update()
	if len(rectangles) != 1 || rectangles[0].Encoding != encodingRaw || rectangles[0].Width != testWidth || rectangles[0].Height != testHeight {
		t.Fatalf("update %+v, want one full raw rectangle", rectangles)
	}
	if pixel := rectangles[0].data[100*testWidth+100]; pixel&7 < 5 || pixel>>3&7 > 1 || pixel>>6 > 0 {
		t.Errorf("red pixel came as %#02x in an 8-bit format with red in the low 3 bits", pixel)
	}
}

func TestRawViewerGetsTheWholePictureAfterH264(t *testing.T) {
	b := startBench(t, &fakeAuth{vncPassword: testVNCKey})
	v := b.connect(t, encodingH264)
	frame := picture(testWidth, testHeight, gray, image.Rectangle{}, gray)

	v.request(false)
	b.server.PushJPEG(frame)
	if rectangles := v.update(); len(rectangles) != 1 || rectangles[0].Encoding != encodingRaw {
		t.Fatalf("first update %+v, want one raw rectangle", rectangles)
	}

	b.server.SetScreen(Screen{Width: testWidth, Height: testHeight, Signal: true, H264: true})
	v.request(true)
	b.server.PushH264(keyframeH264)
	if rectangles := v.update(); len(rectangles) != 1 || rectangles[0].Encoding != encodingH264 {
		t.Fatalf("update on the H.264 screen %+v, want one H.264 rectangle", rectangles)
	}

	b.server.SetScreen(Screen{Width: testWidth, Height: testHeight, Signal: true})
	v.request(true)
	b.server.PushJPEG(frame)
	rectangles := v.update()
	if len(rectangles) != 1 || rectangles[0].Encoding != encodingRaw || rectangles[0].Width != testWidth || rectangles[0].Height != testHeight {
		t.Fatalf("update after H.264 %+v, want the whole picture as one raw rectangle", rectangles)
	}
}

func TestScreenChangeThatChangesTheViewerModeIsReported(t *testing.T) {
	b := startBench(t, &fakeAuth{vncPassword: testVNCKey})
	b.server.SetScreen(Screen{Width: testWidth, Height: testHeight, Signal: true, H264: true})
	b.connect(t, encodingH264, encodingTight, encodingQualityLow+6)
	eventually(t, "the connection and the H.264 mode are reported", func() bool { return b.changes.Load() == 2 })

	b.server.SetScreen(Screen{Width: testWidth, Height: testHeight, Signal: true})
	eventually(t, "the change to JPEG is reported", func() bool { return b.changes.Load() == 3 })
	if clients := b.server.Clients(); clients[0].Mode != ModeJPEG {
		t.Errorf("viewer mode %q after the screen left H.264", clients[0].Mode)
	}
}

func TestRawUpdatesForViewersWithoutTight(t *testing.T) {
	b := startBench(t, &fakeAuth{vncPassword: testVNCKey})
	v := b.connect(t, encodingRaw)
	v.setPixelFormat(pixelFormat{
		BitsPerPixel: 16, Depth: 16, BigEndian: 1, TrueColor: 1,
		RedMax: 31, GreenMax: 63, BlueMax: 31, RedShift: 11, GreenShift: 5,
	})
	eventually(t, "viewer is in raw mode", func() bool {
		clients := b.server.Clients()
		return len(clients) == 1 && clients[0].Mode == ModeRaw
	})

	patch := image.Rect(64, 64, 80, 80)
	v.request(false)
	b.server.PushJPEG(picture(testWidth, testHeight, gray, image.Rectangle{}, gray))
	rectangles := v.update()
	if len(rectangles) != 1 || rectangles[0].Width != testWidth || rectangles[0].Height != testHeight {
		t.Fatalf("first update is not one full rectangle: %d rectangles", len(rectangles))
	}
	pixel := binary.BigEndian.Uint16(rectangles[0].data[2*(100*testWidth+100):])
	if r, g, bl := int(pixel>>11), int(pixel>>5&63), int(pixel&31); abs(r-16) > 1 || abs(g-32) > 2 || abs(bl-16) > 1 {
		t.Errorf("gray pixel decoded as r=%d g=%d b=%d in RGB565", r, g, bl)
	}

	v.request(true)
	b.server.PushJPEG(picture(testWidth, testHeight, gray, patch, red))
	rectangles = v.update()
	area := 0
	for _, rect := range rectangles {
		area += int(rect.Width) * int(rect.Height)
		bounds := image.Rect(int(rect.X), int(rect.Y), int(rect.X)+int(rect.Width), int(rect.Y)+int(rect.Height))
		if !patch.In(bounds) {
			continue
		}
		offset := 2 * ((72-bounds.Min.Y)*bounds.Dx() + 72 - bounds.Min.X)
		pixel := binary.BigEndian.Uint16(rect.data[offset:])
		if r, g := int(pixel>>11), int(pixel>>5&63); r < 24 || g > 12 {
			t.Errorf("changed pixel decoded as r=%d g=%d, want red", r, g)
		}
		patch = image.Rectangle{}
	}
	if !patch.Empty() {
		t.Error("no rectangle covers the changed area")
	}
	if area > 4*rawTile*rawTile {
		t.Errorf("a 16x16 change sent %d pixels; unchanged tiles were sent again", area)
	}
}

func abs(value int) int {
	if value < 0 {
		return -value
	}
	return value
}

func TestH264Passthrough(t *testing.T) {
	b := startBench(t, &fakeAuth{vncPassword: testVNCKey})
	b.server.SetScreen(Screen{Width: testWidth, Height: testHeight, Signal: true, H264: true})
	v := b.connect(t, encodingH264, encodingTight, encodingQualityLow+6)
	eventually(t, "viewer is in H.264 mode", func() bool {
		clients := b.server.Clients()
		return len(clients) == 1 && clients[0].Mode == ModeH264
	})

	v.request(false)
	b.server.PushH264(deltaH264)
	if _, _, _, keyframes := b.video.state(); keyframes != 1 {
		t.Fatalf("a viewer without a keyframe caused %d keyframe requests, want 1", keyframes)
	}
	b.server.PushH264(keyframeH264)
	rectangles := v.update()
	if len(rectangles) != 1 || rectangles[0].Encoding != encodingH264 || !rectangles[0].reset || !bytes.Equal(rectangles[0].data, keyframeH264) {
		t.Fatalf("first H.264 update %+v, want the keyframe with a context reset", rectangles)
	}

	b.server.PushH264(deltaH264)
	b.server.PushH264(nextH264)
	v.request(true)
	rectangles = v.update()
	if len(rectangles) != 2 {
		t.Fatalf("queued frames came as %d rectangles, want 2", len(rectangles))
	}
	for i, want := range [][]byte{deltaH264, nextH264} {
		if got := rectangles[i]; got.Encoding != encodingH264 || got.reset || !bytes.Equal(got.data, want) {
			t.Errorf("queued frame %d came as encoding %d, reset %v, data %x; want H.264 %x with no reset", i, got.Encoding, got.reset, got.data, want)
		}
	}

	for range h264QueueFrames + 1 {
		b.server.PushH264(deltaH264)
	}
	b.server.PushH264(deltaH264)
	b.server.PushH264(keyframeH264)
	v.request(true)
	rectangles = v.update()
	if len(rectangles) != 1 || !rectangles[0].reset || !bytes.Equal(rectangles[0].data, keyframeH264) {
		t.Fatalf("after a queue overflow the viewer got %d rectangles, want a restart at the keyframe", len(rectangles))
	}
}

func TestH264ViewerGetsJPEGWhenTheStreamIsNotH264(t *testing.T) {
	b := startBench(t, &fakeAuth{vncPassword: testVNCKey})
	v := b.connect(t, encodingH264, encodingTight, encodingQualityLow+6)
	frame := picture(testWidth, testHeight, gray, image.Rectangle{}, gray)

	v.request(false)
	b.server.PushH264(keyframeH264)
	b.server.PushJPEG(frame)
	rectangles := v.update()
	if len(rectangles) != 1 || rectangles[0].Encoding != encodingTight || !bytes.Equal(rectangles[0].data, frame) {
		t.Fatalf("update %+v, want the JPEG picture", rectangles)
	}
}

func TestScreenSizeChange(t *testing.T) {
	b := startBench(t, &fakeAuth{vncPassword: testVNCKey})
	follows := b.connect(t, encodingTight, encodingQualityLow+6, encodingDesktopSize)
	fixed := b.connect(t, encodingTight, encodingQualityLow+6)
	eventually(t, "both viewers are registered", func() bool { return len(b.server.Clients()) == 2 })

	follows.request(true)
	fixed.request(true)
	b.server.SetScreen(Screen{Width: 320, Height: 240, Signal: true})

	rectangles := follows.update()
	if len(rectangles) != 1 || rectangles[0].Encoding != encodingDesktopSize || rectangles[0].Width != 320 || rectangles[0].Height != 240 {
		t.Fatalf("update %+v, want a DesktopSize rectangle of 320x240", rectangles)
	}
	frame := picture(320, 240, gray, image.Rectangle{}, gray)
	follows.request(false)
	b.server.PushJPEG(frame)
	if rectangles = follows.update(); rectangles[0].Width != 320 || !bytes.Equal(rectangles[0].data, frame) {
		t.Error("the picture at the new size did not arrive")
	}
	if !fixed.closedByServer() {
		t.Error("a viewer that cannot follow a size change stayed connected")
	}
}

func TestNoSignalPicture(t *testing.T) {
	b := startBench(t, &fakeAuth{vncPassword: testVNCKey})
	v := b.connect(t, encodingTight, encodingQualityLow+6)
	v.request(false)
	eventually(t, "JPEG stream is on", func() bool {
		_, _, streams, _ := b.video.state()
		return len(streams) == 1 && streams[0].enabled
	})
	b.server.SetScreen(Screen{})

	rectangles := v.update()
	if len(rectangles) != 1 || rectangles[0].Encoding != encodingTight {
		t.Fatalf("update %+v, want one Tight rectangle", rectangles)
	}
	decoded, err := jpeg.Decode(bytes.NewReader(rectangles[0].data))
	if err != nil {
		t.Fatal(err)
	}
	if decoded.Bounds().Dx() != testWidth || decoded.Bounds().Dy() != testHeight {
		t.Errorf("placeholder is %v, want the last screen size", decoded.Bounds())
	}
	dark, _, _, _ := decoded.At(2, 2).RGBA()
	lit := false
	for x := range testWidth {
		if level, _, _, _ := decoded.At(x, testHeight/2).RGBA(); level > dark+0x4000 {
			lit = true
		}
	}
	if !lit {
		t.Error("placeholder has no text on the middle line")
	}
	_, _, streams, _ := b.video.state()
	if streams[len(streams)-1].enabled {
		t.Error("JPEG stream stayed on without a signal")
	}
}

func TestLEDStateAndExtendedKeyAcknowledgement(t *testing.T) {
	b := startBench(t, &fakeAuth{vncPassword: testVNCKey})
	v := b.connect(t, encodingLEDState, encodingExtendedKey)
	b.server.SetLEDs(ledCapsLock)
	v.request(true)
	rectangles := v.update()
	if len(rectangles) != 2 || rectangles[0].Encoding != encodingExtendedKey || rectangles[1].Encoding != encodingLEDState || rectangles[1].data[0] != ledCapsLock {
		t.Fatalf("update %+v, want the extended key acknowledgement and the LED state", rectangles)
	}

	v.request(true)
	b.server.SetLEDs(0)
	rectangles = v.update()
	if len(rectangles) != 1 || rectangles[0].Encoding != encodingLEDState || rectangles[0].data[0] != 0 {
		t.Fatalf("update %+v, want only the new LED state", rectangles)
	}
}

func TestInputReachesTheTarget(t *testing.T) {
	b := startBench(t, &fakeAuth{vncPassword: testVNCKey})
	v := b.connect(t)

	v.key(true, 'a')
	v.send(uint8(messageQEMU), uint8(qemuExtendedKey), uint16(1), uint32(0xff52), uint32(0xc8))
	v.send(uint8(messagePointerEvent), uint8(0x04), uint16(testWidth-1), uint16(testHeight-1))
	v.send(uint8(messagePointerEvent), uint8(0x04|pointerWheelUp), uint16(0), uint16(testHeight/2))
	v.send(uint8(messagePointerEvent), uint8(0x04|pointerWheelRight), uint16(0), uint16(0))

	eventually(t, "input events arrive", func() bool {
		reports, pointers, wheels := b.input.state()
		return len(reports) == 2 && len(pointers) == 3 && len(wheels) == 2
	})
	reports, pointers, wheels := b.input.state()
	if want := (Report{Keys: [reportKeys]byte{0x04, 0x52}}); reports[1] != want {
		t.Errorf("keyboard report %+v, want A and Up held", reports[1])
	}
	if want := (pointerCall{absoluteMax, absoluteMax, 0x02}); pointers[0] != want {
		t.Errorf("pointer %+v, want the bottom right corner with the right button", pointers[0])
	}
	if pointers[1].x != 0 || abs(pointers[1].y-absoluteMax/2) > absoluteMax/testHeight {
		t.Errorf("pointer %+v, want the middle of the left edge", pointers[1])
	}
	if !slices.Equal(wheels, [][2]int8{{1, 0}, {0, 1}}) {
		t.Errorf("wheel events %v, want one step up then one step right", wheels)
	}

	_ = v.conn.Close()
	eventually(t, "held keys and buttons are released on disconnect", func() bool {
		reports, pointers, _ := b.input.state()
		return reports[len(reports)-1] == Report{} && pointers[len(pointers)-1].buttons == 0
	})
}

func TestCloseReleasesVideoBeforeItReturns(t *testing.T) {
	b := startBench(t, &fakeAuth{vncPassword: "secret"})
	v := b.connect(t, encodingTight, encodingQualityLow+8)
	v.request(false)
	eventually(t, "the viewer holds video", func() bool {
		holds, _, _, _ := b.video.state()
		return holds == 1
	})

	b.server.Close()

	holds, releases, _, _ := b.video.state()
	if holds != 1 || releases != 1 {
		t.Fatalf("after Close: %d holds and %d releases, want 1 and 1", holds, releases)
	}
}

type failingListener struct {
	net.Listener
	failures atomic.Int32
}

func (l *failingListener) Accept() (net.Conn, error) {
	if l.failures.Add(-1) >= 0 {
		return nil, errors.New("accept: too many open files")
	}
	return l.Listener.Accept()
}

func TestServeAcceptsViewersAfterAFailedAccept(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	failing := &failingListener{Listener: listener}
	failing.failures.Store(2)
	logger := zerolog.Nop()
	server := New(Options{
		Name:    func() string { return "JetKVM test" },
		Auth:    &fakeAuth{vncPassword: testVNCKey},
		Video:   &fakeVideo{},
		Input:   &fakeInput{layout: layoutFor(t, "en-US")},
		Changed: func() {},
		Logger:  &logger,
	})
	served := make(chan error, 1)
	go func() { served <- server.Serve(failing) }()
	t.Cleanup(func() {
		_ = listener.Close()
		server.Close()
	})

	// dial reads the protocol version, which only an accepted connection gets.
	(&bench{address: listener.Addr().String()}).dial(t)
	if left := failing.failures.Load(); left >= 0 {
		t.Fatalf("the viewer was served before the accepts failed, %d failures left", left+1)
	}

	_ = listener.Close()
	select {
	case err := <-served:
		if !errors.Is(err, net.ErrClosed) {
			t.Errorf("Serve ended with %v, want the closed listener error", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not end when the listener closed")
	}
}
