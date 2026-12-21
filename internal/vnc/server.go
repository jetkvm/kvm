package vnc

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"errors"
	"image"
	"image/jpeg"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jetkvm/kvm/internal/keyboard"
	"github.com/rs/zerolog"
)

const (
	MaxClients                = 4
	maxPending                = 8
	maxPendingPerAddress      = MaxClients
	handshakeTimeout          = 2 * time.Minute
	acceptRetryMin            = 5 * time.Millisecond
	acceptRetryMax            = time.Second
	writeTimeout              = 15 * time.Second
	resyncInterval            = 2 * time.Second
	jpegStreamFPS             = 60
	jpegStreamFPS3            = 24
	jpegStreamFPS4            = 18
	jpegStreamFPSTLS          = 35
	jpegStreamFPSCoexist      = 25
	jpegStreamFPSRaw          = 4
	defaultQuality            = 6
	h264QueueBytes            = 4 << 20
	h264QueueFrames           = 120
	h264SHMQueueLimit         = 8
	h264Overflows             = 3
	fallbackWidth             = 1280
	fallbackHeight            = 720
	ledCapsLock               = 0x04
	ModeH264             Mode = "h264"
	ModeJPEG             Mode = "jpeg"
	ModeRaw              Mode = "raw"
)

var (
	errTooManyViewers  = errors.New("too many viewers")
	errPasswordChanged = errors.New("the password changed during sign-in")

	greetingTimeout = 10 * time.Second
)

type Mode string

type Screen struct {
	Width  int
	Height int
	Signal bool
	H264   bool
}

type Video interface {
	Hold()
	Release()
	SetJPEGStream(enabled bool, fps, quality int) error
	RequestKeyframe()
}

type Input interface {
	Keyboard(modifier byte, keys []byte)
	Pointer(x, y int, buttons byte)
	Wheel(vertical, horizontal int8)
	Layout() *keyboard.Layout
}

type Options struct {
	Name    func() string
	Auth    Authenticator
	TLS     *tls.Config
	Video   Video
	Input   Input
	Changed func()
	Logger  *zerolog.Logger
}

type ClientInfo struct {
	Address   string `json:"address"`
	Mode      Mode   `json:"mode"`
	Encrypted bool   `json:"encrypted"`
}

type jpegFrame struct {
	buf         FrameBuffer
	data        []byte
	tightUpdate []byte // pre-framed [4B update][12B rect][2..4B tight][JPEG]
	width       int
	height      int
	sequence    uint64
	placeholder bool

	decodeOnce sync.Once
	decoded    *image.YCbCr
	decodeErr  error
}

func (f *jpegFrame) retain() {
	if f != nil && f.buf != nil {
		f.buf.Retain()
	}
}

func (f *jpegFrame) release() {
	if f != nil && f.buf != nil {
		f.buf.Release()
	}
}

func (f *jpegFrame) decode() (*image.YCbCr, error) {
	f.decodeOnce.Do(func() {
		f.decoded, f.decodeErr = decodeFrame(f.data)
	})
	return f.decoded, f.decodeErr
}

type Server struct {
	opts Options

	mu       sync.Mutex
	clients  map[*client]struct{}
	pending  map[net.Conn]string
	screen   Screen
	frame    *jpegFrame
	sequence uint64
	leds     byte
	closed   bool
	revoked  [2]int
	coexist  bool

	h264Clients atomic.Int32
	ledsAtomic  atomic.Uint32
	screenW     atomic.Int32
	screenH     atomic.Int32

	handlers sync.WaitGroup

	demandMu     sync.Mutex
	held         bool
	streaming    bool
	streamUnsure bool
	streamFPS    int
	quality      int
	// retired is set when Close has ended. From then on, the video belongs
	// to the next server, and this one must not set it.
	retired bool
}

func New(opts Options) *Server {
	s := &Server{
		opts:    opts,
		clients: map[*client]struct{}{},
		pending: map[net.Conn]string{},
		screen:  Screen{Width: fallbackWidth, Height: fallbackHeight},
	}
	s.screenW.Store(fallbackWidth)
	s.screenH.Store(fallbackHeight)
	return s
}

func (s *Server) recountClientsLocked() {
	var h264Count int32
	for c := range s.clients {
		if c.mode(s.screen) == ModeH264 {
			h264Count++
		}
	}
	s.h264Clients.Store(h264Count)
}

// Serve accepts viewers until the listener is closed. A failed accept, for
// example when the process has no free file descriptor, does not end it: the
// listening socket stays open, so viewers that connect later must get an answer.
func (s *Server) Serve(listener net.Listener) error {
	var retryDelay time.Duration
	for {
		conn, err := listener.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return err
			}
			retryDelay = min(max(2*retryDelay, acceptRetryMin), acceptRetryMax)
			s.opts.Logger.Warn().Err(err).Dur("retryIn", retryDelay).Msg("failed to accept a VNC connection")
			time.Sleep(retryDelay)
			continue
		}
		retryDelay = 0
		tuneVNCConn(conn)
		ip, _, err := net.SplitHostPort(conn.RemoteAddr().String())
		if err != nil {
			ip = conn.RemoteAddr().String()
		}
		s.mu.Lock()
		sameAddress := 0
		for _, pending := range s.pending {
			if pending == ip {
				sameAddress++
			}
		}
		refuse := s.closed || len(s.pending) >= maxPending || sameAddress >= maxPendingPerAddress
		if !refuse {
			s.pending[conn] = ip
			s.handlers.Add(1)
		}
		s.mu.Unlock()
		if refuse {
			_ = conn.Close()
			continue
		}
		go func() {
			defer s.handlers.Done()
			s.handle(conn, ip)
		}()
	}
}

func (s *Server) Close() {
	s.mu.Lock()
	s.closed = true
	conns := make([]net.Conn, 0, len(s.pending)+len(s.clients))
	for conn := range s.pending {
		conns = append(conns, conn)
	}
	for c := range s.clients {
		conns = append(conns, c.conn)
	}
	oldFrame := s.frame
	s.frame = nil
	s.mu.Unlock()
	oldFrame.release()
	for _, conn := range conns {
		_ = conn.Close()
	}
	s.handlers.Wait()
	s.demandMu.Lock()
	s.retired = true
	s.demandMu.Unlock()
}

func credentialKind(devicePassword bool) int {
	if devicePassword {
		return 1
	}
	return 0
}

func (s *Server) Disconnect(devicePassword bool) {
	s.mu.Lock()
	s.revoked[credentialKind(devicePassword)]++
	var conns []net.Conn
	for c := range s.clients {
		if c.devicePassword == devicePassword {
			conns = append(conns, c.conn)
		}
	}
	s.mu.Unlock()
	for _, conn := range conns {
		_ = conn.Close()
	}
}

func (s *Server) Clients() []ClientInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	infos := make([]ClientInfo, 0, len(s.clients))
	for c := range s.clients {
		infos = append(infos, ClientInfo{Address: c.ip, Mode: c.mode(s.screen), Encrypted: c.encrypted})
	}
	return infos
}

func (s *Server) SetLEDs(leds byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.leds == leds {
		return
	}
	s.leds = leds
	s.ledsAtomic.Store(uint32(leds))
	for c := range s.clients {
		c.poke()
	}
}

func (s *Server) SetScreen(screen Screen) {
	s.mu.Lock()
	if !screen.Signal || screen.Width <= 0 || screen.Height <= 0 {
		screen = Screen{Width: s.screen.Width, Height: s.screen.Height}
	}
	if screen == s.screen {
		s.mu.Unlock()
		return
	}
	modeChanged := false
	for c := range s.clients {
		modeChanged = modeChanged || c.mode(screen) != c.mode(s.screen)
		c.clearQueueLocked()
		c.synced = false
		c.poke()
	}
	s.screen = screen
	s.screenW.Store(int32(screen.Width))
	s.screenH.Store(int32(screen.Height))
	oldFrame := s.frame
	s.frame = nil
	s.recountClientsLocked()
	s.mu.Unlock()
	oldFrame.release()
	s.showPlaceholder()
	s.apply(false)
	if modeChanged {
		s.changed()
	}
}

func (s *Server) RestartVideo() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for c := range s.clients {
		c.clearQueueLocked()
		c.synced, c.resyncAt = false, time.Time{}
	}
}

func (s *Server) Refresh() {
	s.apply(true)
}

// SetCoexistence reports whether another latency-sensitive streaming session
// (e.g. WebRTC + interactive HID) is sharing the device CPU and NIC.
func (s *Server) SetCoexistence(active bool) {
	s.mu.Lock()
	changed := s.coexist != active
	s.coexist = active
	s.mu.Unlock()
	if changed {
		s.apply(false)
	}
}

func (s *Server) PushJPEG(data []byte) {
	config, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return
	}
	s.mu.Lock()
	if !s.screen.Signal || config.Width != s.screen.Width || config.Height != s.screen.Height {
		s.mu.Unlock()
		return
	}
	if s.frame != nil && bytes.Equal(s.frame.data, data) {
		s.mu.Unlock()
		return
	}
	old := s.publishLocked(&jpegFrame{data: bytes.Clone(data), width: config.Width, height: config.Height})
	s.mu.Unlock()
	old.release()
}

// PushJPEGFrame publishes a zero-copy reference-counted JPEG frame from the
// native shared-memory ring, pre-framing the RFB Tight header once in headroom.
func (s *Server) PushJPEGFrame(fb FrameBuffer) {
	if fb == nil {
		return
	}
	data := fb.FrameBytes()
	if len(data) == 0 {
		return
	}
	width, height := fb.FrameSize()
	if width <= 0 || height <= 0 {
		config, err := jpeg.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return
		}
		width, height = config.Width, config.Height
	}
	tightUpdate, _ := buildTightUpdatePrefix(fb, width, height)

	s.mu.Lock()
	// A closed server has released its picture and will not release another.
	if s.closed || !s.screen.Signal || width != s.screen.Width || height != s.screen.Height {
		s.mu.Unlock()
		return
	}
	// The encoder sends a still screen again at intervals. A picture that
	// equals the one on show is not published again.
	if s.frame != nil && bytes.Equal(s.frame.data, data) {
		s.mu.Unlock()
		return
	}
	fb.Retain()
	old := s.publishLocked(&jpegFrame{
		buf:         fb,
		data:        data,
		tightUpdate: tightUpdate,
		width:       width,
		height:      height,
	})
	s.mu.Unlock()
	old.release()
}

func (s *Server) PushH264(frame []byte) {
	if s.h264Clients.Load() == 0 {
		return
	}
	s.pushH264(nil, frame)
}

// PushH264Frame publishes a zero-copy reference-counted H.264 access unit.
func (s *Server) PushH264Frame(fb FrameBuffer) {
	if fb == nil || s.h264Clients.Load() == 0 {
		return
	}
	s.pushH264(fb, fb.FrameBytes())
}

func (s *Server) pushH264(fb FrameBuffer, frame []byte) {
	var framed []byte
	var framedW, framedH int
	if fb != nil {
		w := int(s.screenW.Load())
		h := int(s.screenH.Load())
		if w > 0 && h > 0 {
			if f, ok := buildH264UpdatePrefix(fb, w, h); ok {
				framed, framedW, framedH = f, w, h
			}
		}
	}

	s.mu.Lock()
	if !s.screen.Signal || !s.screen.H264 {
		s.mu.Unlock()
		return
	}
	keyframe := h264Keyframe(frame)
	needKeyframe, slow := false, false
	var shared []byte
	now := time.Now()
	for c := range s.clients {
		if c.mode(s.screen) != ModeH264 {
			continue
		}
		reset := false
		if !c.synced {
			if !keyframe {
				needKeyframe = needKeyframe || now.After(c.resyncAt)
				continue
			}
			c.synced, reset = true, true
		}
		var item h264Frame
		if fb != nil && len(c.queue) < h264SHMQueueLimit {
			fb.Retain()
			item = h264Frame{
				buf:    fb,
				data:   frame,
				reset:  reset,
				width:  framedW,
				height: framedH,
			}
			if !reset && framedW == s.screen.Width && framedH == s.screen.Height {
				item.framed = framed
			}
		} else {
			if shared == nil {
				shared = bytes.Clone(frame)
			}
			item = h264Frame{data: shared, reset: reset}
		}
		c.queue = append(c.queue, item)
		c.queueBytes += len(item.data)
		if len(c.queue) > h264QueueFrames || c.queueBytes > h264QueueBytes {
			c.clearQueueLocked()
			c.synced = false
			c.resyncAt = now.Add(resyncInterval)
			c.overflows++
			if c.overflows == h264Overflows {
				c.full = true
				slow = !s.closed
				s.recountClientsLocked()
				c.poke()
			}
			continue
		}
		c.poke()
	}
	if slow {
		s.handlers.Add(1)
	}
	s.mu.Unlock()
	if needKeyframe {
		s.opts.Video.RequestKeyframe()
	}
	if slow {
		go func() {
			defer s.handlers.Done()
			s.apply(false)
			s.changed()
		}()
	}
}

func (s *Server) publishLocked(frame *jpegFrame) *jpegFrame {
	s.sequence++
	frame.sequence = s.sequence
	old := s.frame
	s.frame = frame
	for c := range s.clients {
		c.poke()
	}
	return old
}

func (s *Server) showPlaceholder() {
	s.mu.Lock()
	screen := s.screen
	needed := !screen.Signal && len(s.clients) > 0 && s.frame == nil
	s.mu.Unlock()
	if !needed {
		return
	}
	data, err := placeholderJPEG(screen.Width, screen.Height)
	if err != nil {
		s.opts.Logger.Warn().Err(err).Msg("failed to draw the placeholder picture")
		return
	}
	s.mu.Lock()
	var old *jpegFrame
	if s.screen == screen && s.frame == nil {
		old = s.publishLocked(&jpegFrame{data: data, width: screen.Width, height: screen.Height, placeholder: true})
	}
	s.mu.Unlock()
	old.release()
}

func targetJPEGStreamFPS(jpegClients, rawClients int, allEncrypted, coexist bool) int {
	if jpegClients == 0 {
		if rawClients > 0 {
			return jpegStreamFPSRaw
		}
		return jpegStreamFPS
	}
	var fps int
	switch jpegClients {
	case 1, 2:
		fps = jpegStreamFPS
	case 3:
		fps = jpegStreamFPS3
	default:
		fps = jpegStreamFPS4
	}
	if allEncrypted && fps > jpegStreamFPSTLS {
		fps = jpegStreamFPSTLS
	}
	if coexist && fps > jpegStreamFPSCoexist {
		fps = jpegStreamFPSCoexist
	}
	return fps
}

func (s *Server) apply(force bool) {
	s.demandMu.Lock()
	defer s.demandMu.Unlock()
	if s.retired {
		return
	}

	s.mu.Lock()
	hold := len(s.clients) > 0
	stream, quality := false, 0
	jpegClients, rawClients := 0, 0
	allEncrypted := true
	for c := range s.clients {
		if s.screen.Signal && c.started {
			switch c.mode(s.screen) {
			case ModeJPEG:
				stream = true
				jpegClients++
				if !c.encrypted {
					allEncrypted = false
				}
				quality = max(quality, qualityLevels[c.encodings.quality])
			case ModeRaw:
				stream = true
				rawClients++
				quality = max(quality, qualityLevels[c.encodings.quality])
			}
		}
	}
	fps := targetJPEGStreamFPS(jpegClients, rawClients, allEncrypted && jpegClients > 0, s.coexist)
	s.mu.Unlock()

	if hold && (!s.held || force) {
		s.opts.Video.Hold()
	}
	if s.streamUnsure || stream != s.streaming || (stream && (quality != s.quality || fps != s.streamFPS)) || (stream && force) {
		err := s.opts.Video.SetJPEGStream(stream, fps, quality)
		s.streamUnsure = err != nil
		if err != nil {
			s.opts.Logger.Warn().Err(err).Bool("enabled", stream).Msg("failed to set the JPEG stream")
		} else {
			s.streaming, s.streamFPS, s.quality = stream, fps, quality
		}
	}
	if !hold && s.held {
		s.opts.Video.Release()
	}
	s.held = hold
}

func (s *Server) changed() {
	if s.opts.Changed != nil {
		s.opts.Changed()
	}
}

func (s *Server) handle(conn net.Conn, ip string) {
	logger := s.opts.Logger.With().Str("remote", ip).Logger()
	_ = conn.SetDeadline(time.Now().Add(greetingTimeout))

	s.mu.Lock()
	full := len(s.clients) >= MaxClients
	revoked := s.revoked
	s.mu.Unlock()

	shake := &handshake{
		conn: conn,
		rw:   bufio.NewReadWriter(bufio.NewReader(conn), bufio.NewWriterSize(conn, writeBufferBytes)),
		auth: s.opts.Auth,
		tls:  s.opts.TLS,
		ip:   ip,
	}
	if full {
		shake.refusal = errTooManyViewers
	}
	secured, rw, err := shake.run()
	if err == nil {
		_, err = rw.ReadByte()
	}

	s.mu.Lock()
	delete(s.pending, conn)
	if err == nil && (s.closed || len(s.clients) >= MaxClients) {
		err = errTooManyViewers
	}
	if kind := credentialKind(shake.devicePassword); err == nil && s.revoked[kind] != revoked[kind] {
		err = errPasswordChanged
	}
	if err != nil {
		s.mu.Unlock()
		_ = conn.Close()
		logger.Info().Err(err).Msg("VNC connection not started")
		return
	}
	c := &client{
		server:    s,
		conn:      secured,
		rw:        rw,
		ip:        ip,
		encrypted: secured != conn,

		devicePassword: shake.devicePassword,
		wake:           make(chan struct{}, 1),
		done:           make(chan struct{}),
		format:         serverPixelFormat,
		width:          s.screen.Width,
		height:         s.screen.Height,
		encodings:      clientEncodings{quality: defaultQuality},
	}
	c.setDims(s.screen.Width, s.screen.Height)
	s.clients[c] = struct{}{}
	s.recountClientsLocked()
	s.mu.Unlock()

	logger.Info().Bool("encrypted", c.encrypted).Msg("VNC viewer connected")
	s.apply(false)
	s.showPlaceholder()
	s.changed()

	err = c.run()

	s.mu.Lock()
	c.clearQueueLocked()
	delete(s.clients, c)
	s.recountClientsLocked()
	s.mu.Unlock()
	s.apply(false)
	s.changed()
	logger.Info().Err(err).Msg("VNC viewer disconnected")
}
