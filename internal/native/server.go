package native

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/caarlos0/env/v11"
	"github.com/erikdubbelboer/gspt"
	"github.com/rs/zerolog"
)

// Native Process
// stdout - exchange messages with the parent process
// stderr - logging and error messages

var (
	procPrefix    string = "jetkvm: [native]"
	lastProcTitle string
)

const (
	DebugModeFile = "/userdata/jetkvm/.native-debug-mode"
)

func setProcTitle(status string) {
	lastProcTitle = status
	if status != "" {
		status = " " + status
	}
	title := fmt.Sprintf("%s%s", procPrefix, status)
	gspt.SetProcTitle(title)
}

func monitorCrashSignal(ctx context.Context, logger *zerolog.Logger, nativeInstance NativeInterface) {
	logger.Info().Msg("DEBUG mode: will crash the process on SIGHUP signal")

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGHUP)

	for {
		select {
		case sig := <-sigChan:
			logger.Info().Str("signal", sig.String()).Msg("received termination signal")
			nativeInstance.DoNotUseThisIsForCrashTestingOnly()
		case <-ctx.Done():
			logger.Info().Msg("context done, stopping monitor process")
			return
		}
	}
}

func updateProcessTitle(state *VideoState) {
	if state == nil {
		procPrefix = "jetkvm: [native]"
	} else {
		var status string
		if state.Streaming == VideoStreamingStatusInactive {
			status = "inactive"
		} else if !state.Ready {
			status = "not ready"
		} else if state.Error != "" {
			status = state.Error
		} else {
			status = fmt.Sprintf("%s,%dx%d,%.1ffps", state.Streaming.String(), state.Width, state.Height, state.FramePerSecond)
		}
		procPrefix = fmt.Sprintf("jetkvm: [native+video{%s}]", status)
	}
	setProcTitle(lastProcTitle)
}

func newVideoFrameWriter(conn net.Conn, logger *zerolog.Logger) func(kind byte, frame []byte, pts time.Duration) {
	// The single handleVideoFrameChan goroutine calls this writer serially.
	var header [videoFrameHeaderSize]byte
	var slots [2][]byte
	var v net.Buffers
	return func(kind byte, frame []byte, pts time.Duration) {
		binary.LittleEndian.PutUint32(header[:4], uint32(len(frame)))
		binary.LittleEndian.PutUint64(header[4:12], uint64(pts/time.Microsecond))
		header[12] = kind

		// WriteTo consumes both the slice and its entries.
		slots[0], slots[1] = header[:], frame
		v = slots[:]
		n, err := (&v).WriteTo(conn)
		if err == nil && n < videoFrameHeaderSize+int64(len(frame)) {
			err = io.ErrShortWrite
		}
		if err != nil {
			if n < videoFrameHeaderSize {
				logger.Fatal().Err(err).Msg("failed to write frame header to video stream socket")
			} else {
				logger.Fatal().Err(err).Msg("failed to write frame to video stream socket")
			}
		}
	}
}

// RunNativeProcess runs the native process mode
func RunNativeProcess(binaryName string) {
	appCtx, appCtxCancel := context.WithCancel(context.Background())
	defer appCtxCancel()

	logger := nativeLogger.With().Int("pid", os.Getpid()).Logger()
	setProcTitle("starting")

	// Parse native options
	var proxyOptions nativeProxyOptions
	if err := env.Parse(&proxyOptions); err != nil {
		logger.Fatal().Err(err).Msg("failed to parse native proxy options")
	}

	// Connect to video stream socket
	conn, err := net.Dial("unix", proxyOptions.VideoStreamUnixSocket)
	if err != nil {
		logger.Fatal().Err(err).Msg("failed to connect to video stream socket")
	}
	logger.Info().Str("videoStreamSocketPath", proxyOptions.VideoStreamUnixSocket).Msg("connected to video stream socket")

	var sockFile *os.File
	if unixConn, ok := conn.(*net.UnixConn); ok {
		if f, err := unixConn.File(); err == nil {
			sockFile = f
			defer sockFile.Close()
			if err := videoSetTransport(int(sockFile.Fd()), proxyOptions.VideoRingFD); err != nil {
				logger.Warn().Err(err).Int("ringFD", proxyOptions.VideoRingFD).Msg("direct C video transport unavailable, falling back to Go transport")
			} else {
				logger.Info().Int("ringFD", proxyOptions.VideoRingFD).Msg("direct C shared-memory video transport enabled")
			}
		} else {
			logger.Warn().Err(err).Msg("failed to obtain raw fd for video stream socket")
		}
	}

	nativeOptions := proxyOptions.toNativeOptions()
	writeFrame := newVideoFrameWriter(conn, &logger)
	nativeOptions.OnVideoFrameReceived = func(frame []byte, pts time.Duration, codec int) {
		writeFrame(videoFrameKind(codec), frame, pts)
	}
	nativeOptions.OnJPEGFrameReceived = func(frame []byte, pts time.Duration) {
		writeFrame(videoFrameKindJPEG, frame, pts)
	}
	nativeOptions.OnVideoStateChange = func(state VideoState) {
		updateProcessTitle(&state)
	}

	// Create native instance
	nativeInstance := NewNative(*nativeOptions)
	gspt.SetProcTitle("jetkvm: [native] initializing")

	// Start native instance
	if err := nativeInstance.Start(); err != nil {
		logger.Fatal().Err(err).Msg("failed to start native instance")
	}

	grpcLogger := logger.With().Str("socketPath", fmt.Sprintf("@%v", proxyOptions.CtrlUnixSocket)).Logger()
	setProcTitle("starting gRPC server")
	// Create gRPC server
	grpcServer := NewGRPCServer(nativeInstance, &grpcLogger)

	logger.Info().Msg("starting gRPC server")
	// Start gRPC server
	server, lis, err := StartGRPCServer(grpcServer, fmt.Sprintf("@%v", proxyOptions.CtrlUnixSocket), &logger)
	if err != nil {
		logger.Fatal().Err(err).Msg("failed to start gRPC server")
	}
	setProcTitle("ready")

	if _, err := os.Stat(DebugModeFile); err == nil {
		logger.Info().Msg("DEBUG mode: enabled")
		go monitorCrashSignal(appCtx, &logger, nativeInstance)
	}

	// Signal that we're ready by writing handshake message to stdout (for parent to read)
	// Stdout.Write is used to avoid buffering the message
	_, err = os.Stdout.Write([]byte(proxyOptions.HandshakeMessage + "\n"))
	if err != nil {
		logger.Fatal().Err(err).Msg("failed to write handshake message to stdout")
	}

	// Set up signal handling
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGTERM, syscall.SIGINT)

	// Wait for signal
	sig := <-sigChan
	logger.Info().
		Str("signal", sig.String()).
		Msg("received termination signal")

	// Graceful shutdown might stuck forever,
	// we will use Stop() instead to force quit the gRPC server,
	// we can implement a graceful shutdown with a timeout in the future if needed
	server.Stop()
	lis.Close()

	logger.Info().Msg("native process exiting")
}
