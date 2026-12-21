package vnc

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"errors"
	"image/jpeg"
	"net"
	"sync"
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
	jpegStreamFPS             = 15
	defaultQuality            = 6
	h264QueueBytes            = 4 << 20
	h264QueueFrames           = 120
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
	data        []byte
	width       int
	height      int
	sequence    uint64
	placeholder bool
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

	handlers sync.WaitGroup

	demandMu     sync.Mutex
	held         bool
	streaming    bool
	streamUnsure bool
	quality      int
}

func New(opts Options) *Server {
	return &Server{
		opts:    opts,
		clients: map[*client]struct{}{},
		pending: map[net.Conn]string{},
		screen:  Screen{Width: fallbackWidth, Height: fallbackHeight},
	}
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
	s.mu.Unlock()
	for _, conn := range conns {
		_ = conn.Close()
	}
	s.handlers.Wait()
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
		c.queue, c.queueBytes, c.synced = nil, 0, false
		c.poke()
	}
	s.screen = screen
	s.frame = nil
	s.mu.Unlock()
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
		c.queue, c.queueBytes, c.synced, c.resyncAt = nil, 0, false, time.Time{}
	}
}

func (s *Server) Refresh() {
	s.apply(true)
}

func (s *Server) PushJPEG(data []byte) {
	config, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.screen.Signal || config.Width != s.screen.Width || config.Height != s.screen.Height {
		return
	}
	if s.frame != nil && bytes.Equal(s.frame.data, data) {
		return
	}
	s.publish(&jpegFrame{data: bytes.Clone(data), width: config.Width, height: config.Height})
}

func (s *Server) PushH264(frame []byte) {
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
		if shared == nil {
			shared = bytes.Clone(frame)
		}
		c.queue = append(c.queue, h264Frame{data: shared, reset: reset})
		c.queueBytes += len(shared)
		if len(c.queue) > h264QueueFrames || c.queueBytes > h264QueueBytes {
			c.queue, c.queueBytes, c.synced = nil, 0, false
			c.resyncAt = now.Add(resyncInterval)
			c.overflows++
			if c.overflows == h264Overflows {
				c.full = true
				slow = !s.closed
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

func (s *Server) publish(frame *jpegFrame) {
	s.sequence++
	frame.sequence = s.sequence
	s.frame = frame
	for c := range s.clients {
		c.poke()
	}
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
	defer s.mu.Unlock()
	if s.screen == screen && s.frame == nil {
		s.publish(&jpegFrame{data: data, width: screen.Width, height: screen.Height, placeholder: true})
	}
}

func (s *Server) apply(force bool) {
	s.demandMu.Lock()
	defer s.demandMu.Unlock()

	s.mu.Lock()
	hold := len(s.clients) > 0
	stream, quality := false, 0
	for c := range s.clients {
		if s.screen.Signal && c.started && c.mode(s.screen) != ModeH264 {
			stream = true
			quality = max(quality, qualityLevels[c.encodings.quality])
		}
	}
	s.mu.Unlock()

	if hold && (!s.held || force) {
		s.opts.Video.Hold()
	}
	if s.streamUnsure || stream != s.streaming || (stream && quality != s.quality) || (stream && force) {
		err := s.opts.Video.SetJPEGStream(stream, jpegStreamFPS, quality)
		s.streamUnsure = err != nil
		if err != nil {
			s.opts.Logger.Warn().Err(err).Bool("enabled", stream).Msg("failed to set the JPEG stream")
		} else {
			s.streaming, s.quality = stream, quality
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
	s.clients[c] = struct{}{}
	s.mu.Unlock()

	logger.Info().Bool("encrypted", c.encrypted).Msg("VNC viewer connected")
	s.apply(false)
	s.showPlaceholder()
	s.changed()

	err = c.run()

	s.mu.Lock()
	delete(s.clients, c)
	s.mu.Unlock()
	s.apply(false)
	s.changed()
	logger.Info().Err(err).Msg("VNC viewer disconnected")
}
