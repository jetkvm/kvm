package native

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Masterminds/semver/v3"
	"github.com/jetkvm/kvm/internal/diagnostics"
	"github.com/jetkvm/kvm/internal/supervisor"
	"github.com/jetkvm/kvm/internal/utils"
	"github.com/rs/zerolog"
)

const (
	// maxFrameSize is the largest encoded H.264/H.265 frame we deliver: the VENC
	// stream buffer size at 1080p (u32BufSize in cgo/video.c), which bounds one
	// encoder packet. The w*h*3/2 is that buffer's sizing, not the wire format.
	maxFrameSize = 1920 * 1080 * 3 / 2
	// maxDiscardSize is the protocol safety ceiling for skipping a frame above
	// maxFrameSize. Larger lengths mean a corrupt header and close the stream.
	maxDiscardSize                 = 2 * maxFrameSize
	videoFrameHeaderSize           = 4 + 8 + 1
	videoFrameKindH264        byte = 0
	videoFrameKindJPEG        byte = 1
	videoFrameKindH265        byte = 2
	minFrameBufferSize             = 64 << 10
	defaultMaxRestartAttempts uint = 5
)

// videoFrameDiscardTimeout bounds how long skipping one oversized frame may take,
// so a peer that stalls mid-frame cannot pin the reader.
var videoFrameDiscardTimeout = 5 * time.Second

type nativeProxyOptions struct {
	Disable               bool            `env:"JETKVM_NATIVE_DISABLE"`
	SystemVersion         *semver.Version `env:"JETKVM_NATIVE_SYSTEM_VERSION"`
	AppVersion            *semver.Version `env:"JETKVM_NATIVE_APP_VERSION"`
	DisplayRotation       uint16          `env:"JETKVM_NATIVE_DISPLAY_ROTATION"`
	DefaultQualityFactor  float64         `env:"JETKVM_NATIVE_DEFAULT_QUALITY_FACTOR"`
	CtrlUnixSocket        string          `env:"JETKVM_NATIVE_CTRL_UNIX_SOCKET"`
	VideoStreamUnixSocket string          `env:"JETKVM_NATIVE_VIDEO_STREAM_UNIX_SOCKET"`
	VideoRingFD           int             `env:"JETKVM_NATIVE_VIDEO_RING_FD"`
	BinaryPath            string          `env:"JETKVM_NATIVE_BINARY_PATH"`
	LoggerLevel           zerolog.Level   `env:"JETKVM_NATIVE_LOGGER_LEVEL"`
	HandshakeMessage      string          `env:"JETKVM_NATIVE_HANDSHAKE_MESSAGE"`
	MaxRestartAttempts    uint

	OnVideoFrameReceived func(frame []byte, pts time.Duration, codec int)
	OnVideoFrameBuffer   func(frame *FrameBuffer, pts time.Duration, codec int)
	OnJPEGFrameReceived  func(frame []byte, pts time.Duration)
	OnJPEGFrameBuffer    func(frame *FrameBuffer, pts time.Duration)
	OnIndevEvent         func(event string)
	OnRpcEvent           func(event string)
	OnVideoStateChange   func(state VideoState)
	OnNativeRestart      func()
	GetSessionInfo       func() diagnostics.SessionInfo
}

func randomId(binaryLength int) string {
	s := make([]byte, binaryLength)
	_, err := rand.Read(s)
	if err != nil {
		nativeLogger.Error().Err(err).Msg("failed to generate random ID")
		return strings.Repeat("0", binaryLength*2) // return all zeros if error
	}
	return hex.EncodeToString(s)
}

func (n *NativeOptions) toProxyOptions() *nativeProxyOptions {
	// random 16 bytes hex string
	handshakeMessage := randomId(16)
	maxRestartAttempts := defaultMaxRestartAttempts
	if n.MaxRestartAttempts > 0 {
		maxRestartAttempts = n.MaxRestartAttempts
	}
	return &nativeProxyOptions{
		SystemVersion:        n.SystemVersion,
		AppVersion:           n.AppVersion,
		DisplayRotation:      n.DisplayRotation,
		DefaultQualityFactor: n.DefaultQualityFactor,
		OnVideoFrameReceived: n.OnVideoFrameReceived,
		OnVideoFrameBuffer:   n.OnVideoFrameBuffer,
		OnJPEGFrameReceived:  n.OnJPEGFrameReceived,
		OnJPEGFrameBuffer:    n.OnJPEGFrameBuffer,
		OnIndevEvent:         n.OnIndevEvent,
		OnRpcEvent:           n.OnRpcEvent,
		OnVideoStateChange:   n.OnVideoStateChange,
		OnNativeRestart:      n.OnNativeRestart,
		GetSessionInfo:       n.GetSessionInfo,
		HandshakeMessage:     handshakeMessage,
		MaxRestartAttempts:   maxRestartAttempts,
	}
}

func (p *nativeProxyOptions) toNativeOptions() *NativeOptions {
	return &NativeOptions{
		SystemVersion:        p.SystemVersion,
		AppVersion:           p.AppVersion,
		DisplayRotation:      p.DisplayRotation,
		DefaultQualityFactor: p.DefaultQualityFactor,
	}
}

// cmdWrapper wraps exec.Cmd to implement processCmd interface
type cmdWrapper struct {
	*exec.Cmd
	stdoutHandler *nativeProxyStdoutHandler
}

func (c *cmdWrapper) GetProcess() interface {
	Kill() error
	Signal(sig interface{}) error
} {
	return &processWrapper{Process: c.Process}
}

type processWrapper struct {
	*os.Process
}

func (p *processWrapper) Signal(sig interface{}) error {
	if sig == nil {
		// Check if process is alive by sending signal 0
		return p.Process.Signal(os.Signal(syscall.Signal(0)))
	}
	if s, ok := sig.(os.Signal); ok {
		return p.Process.Signal(s)
	}
	return fmt.Errorf("invalid signal type")
}

// NativeProxy is a proxy that communicates with a separate native process
type NativeProxy struct {
	nativeUnixSocket      string
	videoStreamUnixSocket string
	videoStreamListener   net.Listener
	binaryPath            string

	startMu sync.Mutex // mutex for the start process (context and isStopped)
	ctx     context.Context
	cancel  context.CancelFunc

	client   *GRPCClient
	clientMu sync.RWMutex // mutex for the client

	cmd   *cmdWrapper
	cmdMu sync.Mutex // mutex for the cmd

	videoRing   *shmRing
	videoRingMu sync.RWMutex

	logger   *zerolog.Logger
	options  *nativeProxyOptions
	diag     *diagnostics.Diagnostics
	restarts uint
	stopped  bool
}

// NewNativeProxy creates a new NativeProxy that spawns a separate process
func NewNativeProxy(opts NativeOptions) (*NativeProxy, error) {
	proxyOptions := opts.toProxyOptions()
	proxyOptions.VideoStreamUnixSocket = fmt.Sprintf("@jetkvm/native/video-stream/%s", randomId(4))

	// Get the current executable path to spawn itself
	exePath, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("failed to get executable path: %w", err)
	}

	// Initialize diagnostics with session info callback
	diag := diagnostics.New(diagnostics.Options{
		GetSessionInfo: proxyOptions.GetSessionInfo,
	})

	proxy := &NativeProxy{
		nativeUnixSocket:      proxyOptions.CtrlUnixSocket,
		videoStreamUnixSocket: proxyOptions.VideoStreamUnixSocket,
		binaryPath:            exePath,
		logger:                nativeLogger,
		options:               proxyOptions,
		diag:                  diag,
		restarts:              0,
	}

	return proxy, nil
}

func (p *NativeProxy) startVideoStreamListener() error {
	if p.videoStreamListener != nil {
		return nil
	}

	logger := p.logger.With().Str("socketPath", p.videoStreamUnixSocket).Logger()
	listener, err := net.Listen("unix", p.videoStreamUnixSocket)
	if err != nil {
		logger.Warn().Err(err).Msg("failed to start video stream listener")
		return fmt.Errorf("failed to start video stream listener: %w", err)
	}
	logger.Info().Msg("video stream listener started")
	p.videoStreamListener = listener

	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				logger.Warn().Err(err).Msg("failed to accept socket")
				continue
			}

			logger.Info().Msg("video stream socket accepted")
			// The slot numbers of a connection belong to the ring of the
			// process that made it, so take the ring here: a handler that
			// starts after a restart must not read them in the next ring.
			go p.handleVideoFrame(conn, p.retainVideoRing())
		}
	}()

	return nil
}

type nativeProxyStdoutHandler struct {
	mu               *sync.Mutex
	handshakeCh      chan bool
	handshakeMessage string
	handshakeDone    bool
}

func (w *nativeProxyStdoutHandler) Write(p []byte) (n int, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if !w.handshakeDone && strings.Contains(string(p), w.handshakeMessage) {
		w.handshakeDone = true
		w.handshakeCh <- true
		return len(p), nil
	}

	os.Stdout.Write(p)

	return len(p), nil
}

func (p *NativeProxy) setVideoRing(ring *shmRing) {
	p.videoRingMu.Lock()
	old := p.videoRing
	p.videoRing = ring
	p.videoRingMu.Unlock()
	if old != nil {
		old.release()
	}
}

func (p *NativeProxy) retainVideoRing() *shmRing {
	p.videoRingMu.RLock()
	ring := p.videoRing
	if ring != nil {
		ring.retain()
	}
	p.videoRingMu.RUnlock()
	return ring
}

func (p *NativeProxy) toProcessCommand() (*cmdWrapper, error) {
	// generate a new random ID for the gRPC socket on each restart
	// sometimes the socket is not closed properly when the process exits
	// this is a workaround to avoid the issue
	p.nativeUnixSocket = fmt.Sprintf("jetkvm/native/grpc/%s", randomId(4))
	p.options.CtrlUnixSocket = p.nativeUnixSocket

	ring, err := newSHMRing()
	if err != nil {
		p.logger.Warn().Err(err).Msg("failed to allocate shared-memory video ring, falling back to socket stream")
		p.options.VideoRingFD = -1
		p.setVideoRing(nil)
	} else {
		p.options.VideoRingFD = 3
		p.setVideoRing(ring)
	}

	envArgs, err := utils.MarshalEnv(p.options)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal environment variables: %w", err)
	}

	cmd := &cmdWrapper{
		Cmd: exec.Command(
			p.binaryPath,
			"-subcomponent=native",
		),
		stdoutHandler: &nativeProxyStdoutHandler{
			mu:               &sync.Mutex{},
			handshakeCh:      make(chan bool),
			handshakeMessage: p.options.HandshakeMessage,
		},
	}
	cmd.Stdout = cmd.stdoutHandler
	cmd.Stderr = os.Stderr
	if ring != nil {
		cmd.ExtraFiles = []*os.File{ring.file}
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setpgid:   true,
		Pdeathsig: syscall.SIGTERM,
	}
	// Set environment variable to indicate native process mode
	cmd.Env = append(
		os.Environ(),
		envArgs...,
	)

	return cmd, nil
}

func videoFrameKind(codec int) byte {
	if codec == VideoCodecH265 {
		return videoFrameKindH265
	}
	return videoFrameKindH264
}

func writeVideoFrame(w io.Writer, kind byte, frame []byte, pts time.Duration) error {
	var header [videoFrameHeaderSize]byte
	binary.LittleEndian.PutUint32(header[:4], uint32(len(frame)))
	binary.LittleEndian.PutUint64(header[4:12], uint64(pts/time.Microsecond))
	header[12] = kind
	if _, err := w.Write(header[:]); err != nil {
		return err
	}
	_, err := w.Write(frame)
	return err
}

func (p *NativeProxy) dispatchFrameBuffer(kind byte, fb *FrameBuffer, pts time.Duration) {
	switch kind {
	case videoFrameKindJPEG:
		if p.options.OnJPEGFrameBuffer != nil {
			p.options.OnJPEGFrameBuffer(fb, pts)
		} else if p.options.OnJPEGFrameReceived != nil {
			p.options.OnJPEGFrameReceived(fb.Data, pts)
		}
	case videoFrameKindH265:
		if p.options.OnVideoFrameBuffer != nil {
			p.options.OnVideoFrameBuffer(fb, pts, VideoCodecH265)
		} else if p.options.OnVideoFrameReceived != nil {
			p.options.OnVideoFrameReceived(fb.Data, pts, VideoCodecH265)
		}
	default:
		if p.options.OnVideoFrameBuffer != nil {
			p.options.OnVideoFrameBuffer(fb, pts, VideoCodecH264)
		} else if p.options.OnVideoFrameReceived != nil {
			p.options.OnVideoFrameReceived(fb.Data, pts, VideoCodecH264)
		}
	}
}

// handleVideoFrame reads the frames of one connection. It takes over the
// caller's reference to ring, the ring that was in use when the connection
// was accepted.
func (p *NativeProxy) handleVideoFrame(conn net.Conn, ring *shmRing) {
	defer conn.Close()
	defer ring.release()

	reader := bufio.NewReaderSize(conn, 4096)
	// Grown on demand: encoded frames are usually tens of KB.
	var inboundPacket []byte
	var header [videoFrameHeaderSize]byte
	var shmTrailer [videoFrameSHMTrailer]byte
	emptyLogger := p.logger.Sample(&zerolog.BurstSampler{Burst: 1, Period: 10 * time.Second})

	for {
		_, err := io.ReadFull(reader, header[:])
		if err != nil {
			if err != io.EOF {
				p.logger.Warn().Err(err).Msg("failed to read frame header from socket")
			}
			break
		}

		frameSize := binary.LittleEndian.Uint32(header[:4])
		pts := time.Duration(binary.LittleEndian.Uint64(header[4:])) * time.Microsecond
		if frameSize == 0 {
			// The header keeps framing intact and there is nothing to decode.
			emptyLogger.Warn().Dur("pts", pts).Msg("skipping empty video frame")
			continue
		}
		if frameSize > maxDiscardSize {
			p.logger.Error().Uint32("frameSize", frameSize).Msg("video frame exceeds discard limit")
			break
		}
		rawKind := header[12]
		if frameSize > maxFrameSize {
			p.logger.Warn().Uint32("frameSize", frameSize).Uint32("maxFrameSize", maxFrameSize).
				Msg("discarding oversized video frame")
			// A shared-memory frame carries only its trailer on the socket.
			discardSize := int64(frameSize)
			if rawKind&videoFrameKindSHMMask != 0 {
				discardSize = videoFrameSHMTrailer
			}
			if err := discardVideoFrame(conn, reader, discardSize); err != nil {
				p.logger.Warn().Err(err).Msg("failed to discard oversized video frame")
				break
			}
			continue
		}

		if rawKind&videoFrameKindSHMMask != 0 {
			if _, err := io.ReadFull(reader, shmTrailer[:]); err != nil {
				p.logger.Warn().Err(err).Msg("failed to read shm video trailer from socket")
				break
			}
			slot := binary.LittleEndian.Uint32(shmTrailer[0:4])
			width := int(binary.LittleEndian.Uint16(shmTrailer[4:6]))
			height := int(binary.LittleEndian.Uint16(shmTrailer[6:8]))
			fb, ok := ring.wrapSlot(slot, frameSize, width, height)
			if !ok {
				p.logger.Warn().Uint32("slot", slot).Uint32("frameSize", frameSize).Msg("invalid shm video frame descriptor")
				continue
			}
			p.dispatchFrameBuffer(rawKind&^videoFrameKindSHMMask, fb, pts)
			fb.Release()
			continue
		}

		// Legacy inline payload path (also used as fallback for >512KB frames and unit tests).
		if int(frameSize) > cap(inboundPacket) {
			inboundPacket = make([]byte, min(max(int(frameSize), 2*cap(inboundPacket), minFrameBufferSize), maxFrameSize))
		}
		_, err = io.ReadFull(reader, inboundPacket[:frameSize])
		if err != nil {
			p.logger.Warn().Err(err).Msg("failed to read video frame from socket")
			break
		}

		switch rawKind {
		case videoFrameKindJPEG:
			if p.options.OnJPEGFrameBuffer != nil {
				fb := WrapFrameSlice(bytes.Clone(inboundPacket[:frameSize]), 0, 0)
				p.options.OnJPEGFrameBuffer(fb, pts)
				fb.Release()
			} else if p.options.OnJPEGFrameReceived != nil {
				p.options.OnJPEGFrameReceived(inboundPacket[:frameSize], pts)
			}
		case videoFrameKindH265:
			if p.options.OnVideoFrameBuffer != nil {
				fb := WrapFrameSlice(bytes.Clone(inboundPacket[:frameSize]), 0, 0)
				p.options.OnVideoFrameBuffer(fb, pts, VideoCodecH265)
				fb.Release()
			} else if p.options.OnVideoFrameReceived != nil {
				p.options.OnVideoFrameReceived(inboundPacket[:frameSize], pts, VideoCodecH265)
			}
		default:
			if p.options.OnVideoFrameBuffer != nil {
				fb := WrapFrameSlice(bytes.Clone(inboundPacket[:frameSize]), 0, 0)
				p.options.OnVideoFrameBuffer(fb, pts, VideoCodecH264)
				fb.Release()
			} else if p.options.OnVideoFrameReceived != nil {
				p.options.OnVideoFrameReceived(inboundPacket[:frameSize], pts, VideoCodecH264)
			}
		}
	}
}

// discardVideoFrame drops discardSize bytes of the current frame from reader,
// which reads conn, and gives up if the peer stalls past videoFrameDiscardTimeout.
func discardVideoFrame(conn net.Conn, reader io.Reader, discardSize int64) error {
	if err := conn.SetReadDeadline(time.Now().Add(videoFrameDiscardTimeout)); err != nil {
		return err
	}
	if _, err := io.CopyN(io.Discard, reader, discardSize); err != nil {
		return err
	}
	return conn.SetReadDeadline(time.Time{})
}

// it should be only called by start() method, as it isn't thread-safe
func (p *NativeProxy) setUpGRPCClient() error {
	// wait until handshake completed
	select {
	case <-p.cmd.stdoutHandler.handshakeCh:
		p.logger.Info().Msg("handshake completed")
	case <-time.After(10 * time.Second):
		p.logger.Error().Msg("[HANDSHAKE] TIMEOUT - handshake not completed within 10 seconds. Child process may be stuck during initialization.")
		p.diag.LogAll("handshake")
		return fmt.Errorf("handshake not completed within 10 seconds")
	}

	logger := p.logger.With().Str("socketPath", "@"+p.nativeUnixSocket).Logger()
	client, err := NewGRPCClient(grpcClientOptions{
		SocketPath:         p.nativeUnixSocket,
		Logger:             &logger,
		OnIndevEvent:       p.options.OnIndevEvent,
		OnRpcEvent:         p.options.OnRpcEvent,
		OnVideoStateChange: p.options.OnVideoStateChange,
	})

	logger.Info().Msg("created gRPC client")
	if err != nil {
		return fmt.Errorf("failed to create gRPC client: %w", err)
	}
	p.client = client

	// Wait for ready signal from the native process
	if err := p.client.WaitReady(); err != nil {
		// Clean up if ready failed
		if p.cmd.Process != nil {
			_ = p.cmd.Process.Kill()
			_ = p.cmd.Wait()
		}
		return fmt.Errorf("failed to wait for ready: %w", err)
	}

	// Call on native restart callback if it exists and restarts are greater than 0
	if p.options.OnNativeRestart != nil && p.restarts > 0 {
		go p.options.OnNativeRestart()
	}

	return nil
}

func (p *NativeProxy) doStart() error {
	p.cmdMu.Lock()
	defer p.cmdMu.Unlock()

	// lock OS thread to prevent the process from being moved to a different thread
	// see also https://go.dev/issue/27505
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	cmd, err := p.toProcessCommand()
	if err != nil {
		return fmt.Errorf("failed to create process: %w", err)
	}

	p.cmd = cmd

	if err := p.cmd.Start(); err != nil {
		return fmt.Errorf("failed to start native process: %w", err)
	}

	// here we'll replace the logger with a new one that includes the process ID
	// there's no need to lock the mutex here as the side effect is acceptable
	newLogger := p.logger.With().Int("pid", p.cmd.Process.Pid).Logger()
	p.logger = &newLogger

	p.logger.Info().Msg("native process started")

	if err := p.setUpGRPCClient(); err != nil {
		return fmt.Errorf("failed to set up gRPC client: %w", err)
	}

	return nil
}

// Start starts the native process
func (p *NativeProxy) Start() error {
	p.startMu.Lock()
	defer p.startMu.Unlock()

	p.ctx, p.cancel = context.WithCancel(context.Background())

	if p.stopped {
		return fmt.Errorf("proxy is stopped")
	}

	if err := p.startVideoStreamListener(); err != nil {
		return fmt.Errorf("failed to start video stream listener: %w", err)
	}

	if err := p.doStart(); err != nil {
		return fmt.Errorf("failed to start native process: %w", err)
	}

	go p.monitorProcess()

	return nil
}

// monitorProcess monitors the native process and restarts it if it crashes
func (p *NativeProxy) monitorProcess() {
	for {
		if p.stopped {
			return
		}

		select {
		case <-p.ctx.Done():
			p.logger.Trace().Msg("context done, stopping monitor process [before wait]")
			return
		default:
		}

		p.cmdMu.Lock()
		err := fmt.Errorf("native process not started")
		if p.cmd != nil {
			err = p.cmd.Wait()
		}
		p.cmdMu.Unlock()

		if p.stopped {
			return
		}

		select {
		case <-p.ctx.Done():
			p.logger.Trace().Msg("context done, stopping monitor process [after wait]")
			return
		default:
		}

		p.logger.Warn().Err(err).Msg("native process exited, restarting ...")

		// Log diagnostics before restarting
		p.diag.LogAll("crash")

		// Wait a bit before restarting
		time.Sleep(1 * time.Second)

		// Restart the process
		if err := p.restartProcess(); err != nil {
			p.logger.Error().Err(err).Msg("failed to restart native process")
			// Wait longer before retrying
			time.Sleep(5 * time.Second)
			continue
		}
	}
}

// restartProcess restarts the native process
func (p *NativeProxy) restartProcess() error {
	p.restarts++
	logger := p.logger.With().Uint("attempt", p.restarts).Uint("maxAttempts", p.options.MaxRestartAttempts).Logger()

	if p.restarts >= p.options.MaxRestartAttempts {
		logger.Fatal().Msgf("max restart attempts reached, exiting: %s", supervisor.FailsafeReasonNativeMaxRestartAttemptsReached)
		return fmt.Errorf("max restart attempts reached")
	}

	if p.stopped {
		return fmt.Errorf("proxy is stopped")
	}

	// Close old client
	p.clientMu.Lock()
	if p.client != nil {
		if err := p.client.Close(); err != nil {
			logger.Warn().Err(err).Msg("failed to close gRPC client")
		}
		p.client = nil // set to nil to avoid closing it again
	}
	p.clientMu.Unlock()
	logger.Info().Msg("gRPC client closed")

	logger.Info().Msg("attempting to restart native process")
	if err := p.doStart(); err != nil {
		logger.Error().Err(err).Msg("failed to start native process")
		return fmt.Errorf("failed to start native process: %w", err)
	}

	logger.Info().Msg("native process restarted successfully")
	return nil
}

// Stop stops the native process
func (p *NativeProxy) Stop() error {
	p.startMu.Lock()
	defer p.startMu.Unlock()

	p.stopped = true

	if p.cmd.Process != nil {
		if err := p.cmd.Process.Kill(); err != nil {
			return fmt.Errorf("failed to kill native process: %w", err)
		}
		_ = p.cmd.Wait()
	}

	p.setVideoRing(nil)
	return nil
}

func zeroValue[V string | bool | float64 | int | *Snapshot]() V {
	var v V
	return v
}

func nativeProxyClientExec[K comparable, V string | bool | float64 | int | *Snapshot](p *NativeProxy, fn func(*GRPCClient) (V, error)) (V, error) {
	p.clientMu.RLock()
	defer p.clientMu.RUnlock()

	if p.client == nil {
		return zeroValue[V](), fmt.Errorf("gRPC client not initialized")
	}

	return fn(p.client)
}

func nativeProxyClientExecWithoutArgument(p *NativeProxy, fn func(*GRPCClient) error) error {
	p.clientMu.RLock()
	defer p.clientMu.RUnlock()

	if p.client == nil {
		return fmt.Errorf("gRPC client not initialized")
	}

	return fn(p.client)
}

// Implement all Native methods by forwarding to gRPC client
func (p *NativeProxy) VideoSetSleepMode(enabled bool) error {
	return nativeProxyClientExecWithoutArgument(p, func(client *GRPCClient) error {
		return client.VideoSetSleepMode(enabled)
	})
}

func (p *NativeProxy) VideoGetSleepMode() (bool, error) {
	return nativeProxyClientExec[bool](p, func(client *GRPCClient) (bool, error) {
		return client.VideoGetSleepMode()
	})
}

func (p *NativeProxy) VideoSleepModeSupported() bool {
	result, _ := nativeProxyClientExec[bool](p, func(client *GRPCClient) (bool, error) {
		return client.VideoSleepModeSupported(), nil
	})
	return result
}

func (p *NativeProxy) VideoSetQualityFactor(factor float64) error {
	return nativeProxyClientExecWithoutArgument(p, func(client *GRPCClient) error {
		return client.VideoSetQualityFactor(factor)
	})
}

func (p *NativeProxy) VideoGetQualityFactor() (float64, error) {
	return nativeProxyClientExec[float64](p, func(client *GRPCClient) (float64, error) {
		return client.VideoGetQualityFactor()
	})
}

func (p *NativeProxy) VideoSetCodecType(codecType int) error {
	return nativeProxyClientExecWithoutArgument(p, func(client *GRPCClient) error {
		return client.VideoSetCodecType(codecType)
	})
}

func (p *NativeProxy) VideoGetCodecType() (int, error) {
	return nativeProxyClientExec[int](p, func(client *GRPCClient) (int, error) {
		return client.VideoGetCodecType()
	})
}

func (p *NativeProxy) VideoSetEDID(edid string) error {
	return nativeProxyClientExecWithoutArgument(p, func(client *GRPCClient) error {
		return client.VideoSetEDID(edid)
	})
}

func (p *NativeProxy) VideoGetEDID() (string, error) {
	return nativeProxyClientExec[string](p, func(client *GRPCClient) (string, error) {
		return client.VideoGetEDID()
	})
}

func (p *NativeProxy) VideoLogStatus() (string, error) {
	return nativeProxyClientExec[string](p, func(client *GRPCClient) (string, error) {
		return client.VideoLogStatus()
	})
}

func (p *NativeProxy) VideoStop() error {
	return nativeProxyClientExecWithoutArgument(p, func(client *GRPCClient) error {
		return client.VideoStop()
	})
}

func (p *NativeProxy) VideoRequestKeyframe() error {
	return nativeProxyClientExecWithoutArgument(p, func(client *GRPCClient) error {
		return client.VideoRequestKeyframe()
	})
}

func (p *NativeProxy) VideoSetJPEGStream(stream JPEGStream) error {
	return nativeProxyClientExecWithoutArgument(p, func(client *GRPCClient) error {
		return client.VideoSetJPEGStream(stream)
	})
}

func (p *NativeProxy) VideoStart() error {
	return nativeProxyClientExecWithoutArgument(p, func(client *GRPCClient) error {
		return client.VideoStart()
	})
}

func (p *NativeProxy) VideoSnapshot(opts SnapshotOptions) (*Snapshot, error) {
	return nativeProxyClientExec[*Snapshot](p, func(client *GRPCClient) (*Snapshot, error) {
		return client.VideoSnapshot(opts)
	})
}

func (p *NativeProxy) GetLVGLVersion() (string, error) {
	return nativeProxyClientExec[string](p, func(client *GRPCClient) (string, error) {
		return client.GetLVGLVersion()
	})
}

func (p *NativeProxy) UIObjHide(objName string) (bool, error) {
	result, err := nativeProxyClientExec[bool](p, func(client *GRPCClient) (bool, error) {
		return client.UIObjHide(objName)
	})
	return result, err
}

func (p *NativeProxy) UIObjShow(objName string) (bool, error) {
	result, err := nativeProxyClientExec[bool](p, func(client *GRPCClient) (bool, error) {
		return client.UIObjShow(objName)
	})
	return result, err
}

func (p *NativeProxy) UISetVar(name string, value string) {
	_ = nativeProxyClientExecWithoutArgument(p, func(client *GRPCClient) error {
		client.UISetVar(name, value)
		return nil
	})
}

func (p *NativeProxy) UIGetVar(name string) string {
	result, _ := nativeProxyClientExec[string](p, func(client *GRPCClient) (string, error) {
		return client.UIGetVar(name), nil
	})
	return result
}

func (p *NativeProxy) UIObjAddState(objName string, state string) (bool, error) {
	return nativeProxyClientExec[bool](p, func(client *GRPCClient) (bool, error) {
		return client.UIObjAddState(objName, state)
	})
}

func (p *NativeProxy) UIObjClearState(objName string, state string) (bool, error) {
	return nativeProxyClientExec[bool](p, func(client *GRPCClient) (bool, error) {
		return client.UIObjClearState(objName, state)
	})
}

func (p *NativeProxy) UIObjAddFlag(objName string, flag string) (bool, error) {
	return nativeProxyClientExec[bool](p, func(client *GRPCClient) (bool, error) {
		return client.UIObjAddFlag(objName, flag)
	})
}

func (p *NativeProxy) UIObjClearFlag(objName string, flag string) (bool, error) {
	return nativeProxyClientExec[bool](p, func(client *GRPCClient) (bool, error) {
		return client.UIObjClearFlag(objName, flag)
	})
}

func (p *NativeProxy) UIObjFadeIn(objName string, duration uint32) (bool, error) {
	return nativeProxyClientExec[bool](p, func(client *GRPCClient) (bool, error) {
		return client.UIObjFadeIn(objName, duration)
	})
}

func (p *NativeProxy) UIObjFadeOut(objName string, duration uint32) (bool, error) {
	return nativeProxyClientExec[bool](p, func(client *GRPCClient) (bool, error) {
		return client.UIObjFadeOut(objName, duration)
	})
}

func (p *NativeProxy) UIObjSetLabelText(objName string, text string) (bool, error) {
	return nativeProxyClientExec[bool](p, func(client *GRPCClient) (bool, error) {
		return client.UIObjSetLabelText(objName, text)
	})
}

func (p *NativeProxy) UIObjSetImageSrc(objName string, image string) (bool, error) {
	return nativeProxyClientExec[bool](p, func(client *GRPCClient) (bool, error) {
		return client.UIObjSetImageSrc(objName, image)
	})
}

func (p *NativeProxy) UIObjSetOpacity(objName string, opacity int) (bool, error) {
	return nativeProxyClientExec[bool](p, func(client *GRPCClient) (bool, error) {
		return client.UIObjSetOpacity(objName, opacity)
	})
}

func (p *NativeProxy) DisplaySetRotation(rotation uint16) (bool, error) {
	return nativeProxyClientExec[bool](p, func(client *GRPCClient) (bool, error) {
		return client.DisplaySetRotation(rotation)
	})
}

func (p *NativeProxy) UpdateLabelIfChanged(objName string, newText string) {
	_ = nativeProxyClientExecWithoutArgument(p, func(client *GRPCClient) error {
		client.UpdateLabelIfChanged(objName, newText)
		return nil
	})
}

func (p *NativeProxy) UpdateLabelAndChangeVisibility(objName string, newText string) {
	_ = nativeProxyClientExecWithoutArgument(p, func(client *GRPCClient) error {
		client.UpdateLabelAndChangeVisibility(objName, newText)
		return nil
	})
}

func (p *NativeProxy) SwitchToScreenIf(screenName string, shouldSwitch []string) {
	_ = nativeProxyClientExecWithoutArgument(p, func(client *GRPCClient) error {
		client.SwitchToScreenIf(screenName, shouldSwitch)
		return nil
	})
}

func (p *NativeProxy) SwitchToScreenIfDifferent(screenName string) {
	_ = nativeProxyClientExecWithoutArgument(p, func(client *GRPCClient) error {
		client.SwitchToScreenIfDifferent(screenName)
		return nil
	})
}

func (p *NativeProxy) DoNotUseThisIsForCrashTestingOnly() {
	_ = nativeProxyClientExecWithoutArgument(p, func(client *GRPCClient) error {
		client.DoNotUseThisIsForCrashTestingOnly()
		return nil
	})
}
