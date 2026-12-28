package kvm

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"image/color"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/jetkvm/kvm/internal/usbgadget"
	"github.com/jetkvm/kvm/internal/uvc"
	"github.com/pion/webrtc/v4"
)

const (
	cameraChannelLabel  = "camera"
	cameraNodeName      = "dwc3-gadget"
	cameraRetry         = 100 * time.Millisecond
	cameraConnectWindow = 5 * time.Second
	cameraChunkEnd      = 0x01
	cameraBuffers       = 3

	cameraSocketPath       = "/webrtc/camera"
	cameraSocketHello      = 5 * time.Second
	cameraSocketChunkLimit = 64 << 10

	cameraMicroframesPerSecond = 8000
	cameraPayloadHeader        = 2
)

type CameraState struct {
	Enabled   bool    `json:"enabled"`
	Active    bool    `json:"active"`
	Connected bool    `json:"connected"`
	Streaming bool    `json:"streaming"`
	Sharing   bool    `json:"sharing"`
	Width     int     `json:"width"`
	Height    int     `json:"height"`
	FPS       float64 `json:"fps"`
	MaxSize   int     `json:"maxSize"`
	Received  uint64  `json:"received"`
	Queued    uint64  `json:"queued"`
	Repeated  uint64  `json:"repeated"`
	Dropped   uint64  `json:"dropped"`
	Rejected  uint64  `json:"rejected"`
	Error     string  `json:"error,omitempty"`
}

type cameraStreamMessage struct {
	Socket    string  `json:"socket,omitempty"`
	Streaming bool    `json:"streaming"`
	Width     int     `json:"width"`
	Height    int     `json:"height"`
	FPS       float64 `json:"fps"`
	MaxSize   int     `json:"maxSize"`
	Budget    int     `json:"budget"`
}

type cameraService struct {
	lifecycle sync.Mutex
	cancel    context.CancelFunc
	done      chan struct{}

	mu     sync.Mutex
	device *uvc.Device
	owner  *webrtc.DataChannel
	socket cameraSocket
	stream cameraStreamMessage
	fault  error
}

type cameraSocket struct {
	token string
	close context.CancelFunc
}

var camera cameraService

func cameraFrames() []uvc.Frame {
	frames := make([]uvc.Frame, len(usbgadget.CameraFrames))
	for i, f := range usbgadget.CameraFrames {
		frames[i] = uvc.Frame{
			Width:     uint16(f.Width),
			Height:    uint16(f.Height),
			Intervals: usbgadget.CameraFrameIntervals,
			MaxSize:   uint32(f.MaxSize()),
		}
	}
	return frames
}

var cameraPlaceholders sync.Map

func cameraPlaceholder(width, height int) []byte {
	key := [2]int{width, height}
	if b, ok := cameraPlaceholders.Load(key); ok {
		return b.([]byte)
	}
	b := uvc.SolidJPEG(width, height, color.YCbCr{Y: 0, Cb: 128, Cr: 128})
	cameraPlaceholders.Store(key, b)
	return b
}

func prepareCameraPlaceholders(ctx context.Context) {
	for _, f := range usbgadget.CameraFrames {
		if ctx.Err() != nil {
			return
		}
		cameraPlaceholder(f.Width, f.Height)
	}
}

func findCameraNode() (string, error) {
	entries, err := os.ReadDir("/sys/class/video4linux")
	if err != nil {
		return "", err
	}
	for _, e := range entries {
		name, err := os.ReadFile(filepath.Join("/sys/class/video4linux", e.Name(), "name"))
		if err == nil && strings.TrimSpace(string(name)) == cameraNodeName {
			return filepath.Join("/dev", e.Name()), nil
		}
	}
	return "", errors.New("no USB camera video node")
}

func (c *cameraService) sync(enabled bool) {
	c.lifecycle.Lock()
	defer c.lifecycle.Unlock()
	running := c.cancel != nil
	switch {
	case enabled && !running:
		ctx, cancel := context.WithCancel(context.Background())
		c.cancel, c.done = cancel, make(chan struct{})
		go c.run(ctx, c.done)
	case !enabled && running:
		c.cancel()
		<-c.done
		c.cancel, c.done = nil, nil
	}
}

func (c *cameraService) run(ctx context.Context, done chan<- struct{}) {
	defer close(done)
	go prepareCameraPlaceholders(ctx)
	cameraLogger.Info().Msg("camera service started")
	defer cameraLogger.Info().Msg("camera service stopped")

	var waitingSince time.Time
	for ctx.Err() == nil {
		dev, err := c.open()
		if err != nil {
			if bound, _ := gadget.IsUDCBound(); !bound {
				waitingSince = time.Time{}
			} else if waitingSince.IsZero() {
				waitingSince = time.Now()
			} else if time.Since(waitingSince) > cameraConnectWindow {
				c.giveUp(err)
				return
			}
			sleepContext(ctx, cameraRetry)
			continue
		}
		waitingSince = time.Time{}
		c.setDevice(dev)
		cameraLogger.Info().Msg("USB camera connected")
		err = dev.Run(ctx)
		c.setDevice(nil)
		if ctx.Err() != nil {
			return
		}
		if errors.Is(err, uvc.ErrNodeRemoved) {
			cameraLogger.Info().Msg("USB camera node removed")
			continue
		}
		cameraLogger.Warn().Err(err).Msg("USB camera stopped")
		sleepContext(ctx, cameraRetry)
	}
}

func (c *cameraService) open() (*uvc.Device, error) {
	node, err := findCameraNode()
	if err != nil {
		return nil, err
	}
	control, streaming, err := gadget.CameraInterfaces()
	if err != nil {
		return nil, err
	}
	return uvc.Open(uvc.Config{
		Path:          node,
		Frames:        cameraFrames(),
		MaxPayload:    usbgadget.CameraMaxPacket,
		ControlIntf:   control,
		StreamingIntf: streaming,
		Buffers:       cameraBuffers,
		Placeholder:   cameraPlaceholder,
		OnStream:      c.onStream,
	})
}

func (c *cameraService) giveUp(err error) {
	cameraLogger.Error().Err(err).Dur("window", cameraConnectWindow).
		Msg("USB camera did not connect; removing it from the USB gadget so the other USB devices work")
	c.mu.Lock()
	c.fault = err
	c.mu.Unlock()
	go func() {
		usbDevicesMu.Lock()
		defer usbDevicesMu.Unlock()
		gadget.SetGadgetDevices(effectiveUsbDevices())
		if err := updateUsbGadgetOnly(); err != nil {
			cameraLogger.Error().Err(err).Msg("failed to remove the USB camera from the gadget")
		}
	}()
}

func (c *cameraService) faulted() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.fault != nil
}

func (c *cameraService) clearFault() {
	c.mu.Lock()
	c.fault = nil
	c.mu.Unlock()
}

func (c *cameraService) setDevice(dev *uvc.Device) {
	c.mu.Lock()
	c.device = dev
	if dev == nil {
		c.stream = cameraStreamMessage{}
	}
	c.mu.Unlock()
	if dev == nil {
		c.announce()
	}
}

func (c *cameraService) announce() {
	c.mu.Lock()
	owner, msg := c.owner, c.stream
	msg.Socket = c.socket.token
	c.mu.Unlock()
	sendCameraStream(owner, msg)
}

func (c *cameraService) onStream(stream uvc.Stream, streaming bool) {
	msg := cameraStreamMessage{}
	if streaming {
		msg = cameraStreamMessage{
			Streaming: true,
			Width:     stream.Width,
			Height:    stream.Height,
			FPS:       float64(time.Second) / float64(stream.Interval),
			MaxSize:   stream.MaxSize,
			Budget:    cameraFrameBudget(stream),
		}
	}
	c.mu.Lock()
	c.stream = msg
	c.mu.Unlock()
	cameraLogger.Info().Bool("streaming", streaming).Int("width", msg.Width).Int("height", msg.Height).
		Float64("fps", msg.FPS).Msg("host camera stream changed")
	c.announce()
}

func cameraFrameBudget(stream uvc.Stream) int {
	perSecond := (usbgadget.CameraMaxPacket - cameraPayloadHeader) * cameraMicroframesPerSecond
	return min(stream.MaxSize, int(int64(perSecond)*int64(stream.Interval)/int64(time.Second)))
}

func sendCameraStream(d *webrtc.DataChannel, msg cameraStreamMessage) {
	if d == nil || d.ReadyState() != webrtc.DataChannelStateOpen {
		return
	}
	b, err := json.Marshal(msg)
	if err != nil {
		return
	}
	if err := d.SendText(string(b)); err != nil {
		cameraLogger.Warn().Err(err).Msg("failed to send the camera stream state")
	}
}

func (c *cameraService) attach(d *webrtc.DataChannel) {
	c.mu.Lock()
	closeSocket := c.socket.close
	c.owner = d
	c.socket = cameraSocket{token: rand.Text()}
	c.mu.Unlock()
	if closeSocket != nil {
		closeSocket()
	}
	c.announce()
}

func (c *cameraService) bindSocket(token string, closeSocket context.CancelFunc) *webrtc.DataChannel {
	c.mu.Lock()
	if c.owner == nil || token != c.socket.token {
		c.mu.Unlock()
		return nil
	}
	owner, replaced := c.owner, c.socket.close
	c.socket.close = closeSocket
	c.mu.Unlock()
	if replaced != nil {
		replaced()
	}
	return owner
}

func (c *cameraService) detach(d *webrtc.DataChannel) {
	c.mu.Lock()
	if c.owner != d {
		c.mu.Unlock()
		return
	}
	c.owner = nil
	closeSocket := c.socket.close
	c.socket = cameraSocket{}
	dev, stream := c.device, c.stream
	c.mu.Unlock()
	if closeSocket != nil {
		closeSocket()
	}
	if dev != nil && stream.Streaming {
		dev.PushFrame(cameraPlaceholder(stream.Width, stream.Height))
	}
}

func (c *cameraService) push(d *webrtc.DataChannel, frame []byte) {
	c.mu.Lock()
	dev, owner := c.device, c.owner
	c.mu.Unlock()
	if dev == nil || owner != d {
		return
	}
	dev.PushFrame(frame)
}

func (c *cameraService) maxFrameSize() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stream.MaxSize
}

func (c *cameraService) state() CameraState {
	c.mu.Lock()
	dev, owner, fault := c.device, c.owner, c.fault
	c.mu.Unlock()
	s := CameraState{
		Enabled: config != nil && config.UsbDevices != nil && config.UsbDevices.Camera,
		Active:  gadget != nil && gadget.EffectiveDevices().Camera,
		Sharing: owner != nil,
	}
	if fault != nil {
		s.Error = fault.Error()
	}
	if dev == nil {
		return s
	}
	st := dev.Stats()
	s.Connected = true
	s.Streaming = st.Streaming
	s.Received, s.Queued, s.Repeated, s.Dropped, s.Rejected = st.Received, st.Queued, st.Repeated, st.Dropped, st.Mismatch
	if st.Streaming {
		s.Width, s.Height, s.MaxSize = st.Stream.Width, st.Stream.Height, st.Stream.MaxSize
		s.FPS = float64(time.Second) / float64(st.Stream.Interval)
	}
	return s
}

type cameraAssembler struct {
	frame    []byte
	overflow bool
	receives bool
	started  time.Time
	took     time.Duration
	ended    uint32
}

func (a *cameraAssembler) add(chunk []byte, maxSize int, now time.Time) (frame []byte, ended bool) {
	if len(chunk) == 0 {
		return nil, false
	}
	if !a.receives {
		a.receives, a.started = true, now
	}
	if !a.overflow {
		a.frame = append(a.frame, chunk[1:]...)
		a.overflow = len(a.frame) > maxSize
	}
	if chunk[0]&cameraChunkEnd == 0 {
		return nil, false
	}
	frame, overflow := a.frame, a.overflow
	a.frame, a.overflow, a.receives = frame[:0], false, false
	a.took = now.Sub(a.started)
	a.ended++
	if overflow {
		return nil, true
	}
	return frame, true
}

func (a *cameraAssembler) ack() []byte {
	b := binary.LittleEndian.AppendUint32(nil, a.ended)
	return binary.LittleEndian.AppendUint16(b, uint16(min(a.took.Milliseconds(), math.MaxUint16)))
}

type cameraReceiver struct {
	owner     *webrtc.DataChannel
	assembler cameraAssembler
}

func (r *cameraReceiver) chunk(data []byte) (ack []byte) {
	frame, ended := r.assembler.add(data, camera.maxFrameSize(), time.Now())
	if frame != nil {
		camera.push(r.owner, frame)
	}
	if !ended {
		return nil
	}
	return r.assembler.ack()
}

func handleCameraChannel(d *webrtc.DataChannel) {
	receiver := cameraReceiver{owner: d}
	d.OnOpen(func() { camera.attach(d) })
	d.OnClose(func() { camera.detach(d) })
	d.OnMessage(func(msg webrtc.DataChannelMessage) {
		if msg.IsString {
			return
		}
		if ack := receiver.chunk(msg.Data); ack != nil {
			if err := d.Send(ack); err != nil {
				cameraLogger.Debug().Err(err).Msg("failed to acknowledge a camera frame")
			}
		}
	})
}

func handleCameraSocket(c *gin.Context) {
	ws, err := websocket.Accept(c.Writer, c.Request, nil)
	if err != nil {
		cameraLogger.Warn().Err(err).Msg("failed to accept the camera socket")
		return
	}
	defer func() { _ = ws.CloseNow() }()
	ws.SetReadLimit(cameraSocketChunkLimit)
	ctx, cancel := context.WithCancel(c.Request.Context())
	defer cancel()

	helloCtx, helloDone := context.WithTimeout(ctx, cameraSocketHello)
	typ, token, err := ws.Read(helloCtx)
	helloDone()
	if err != nil || typ != websocket.MessageText {
		_ = ws.Close(websocket.StatusPolicyViolation, "camera token expected")
		return
	}
	owner := camera.bindSocket(string(token), cancel)
	if owner == nil {
		_ = ws.Close(websocket.StatusPolicyViolation, "camera is not shared")
		return
	}

	receiver := cameraReceiver{owner: owner}
	chunk := make([]byte, cameraSocketChunkLimit+1)
	for {
		typ, r, err := ws.Reader(ctx)
		if err != nil {
			return
		}
		n, err := io.ReadFull(r, chunk)
		if err != io.ErrUnexpectedEOF && err != io.EOF {
			return
		}
		if typ != websocket.MessageBinary {
			continue
		}
		if ack := receiver.chunk(chunk[:n]); ack != nil {
			if err := ws.Write(ctx, websocket.MessageBinary, ack); err != nil {
				return
			}
		}
	}
}

func rpcGetCameraState() CameraState {
	return camera.state()
}

func sleepContext(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}
