package kvm

import (
	"errors"
	"os"
	"strconv"
	"syscall"
	"time"

	"github.com/jetkvm/kvm/internal/sync"
	"go.bug.st/serial"
	"golang.org/x/sys/unix"
)

var (
	errSerialPortClosed = errors.New("serial port is not open")
	errNotSerialConsole = errors.New("the serial console extension doesn't own the serial port")
)

type consoleSettings struct {
	mode *serial.Mode
	echo bool
	norm NormalizationOptions
	// keepLineMode stores mode without applying it, so reading the saved
	// settings doesn't undo line settings an RFC 2217 client changed.
	keepLineMode bool
}

type extensionPort struct {
	open func(mode *serial.Mode) (serial.Port, error)

	mu         sync.Mutex
	port       serial.Port
	extension  string
	stop       chan struct{}
	readerDone <-chan struct{}
	atx        *atxLink
	mux        *SerialMux
	broker     *ConsoleBroker
	sink       Sink
	settings   consoleSettings
}

func newExtensionPort(open func(mode *serial.Mode) (serial.Port, error)) *extensionPort {
	return &extensionPort{
		open: open,
		settings: consoleSettings{
			mode: defaultMode,
			norm: NormalizationOptions{Mode: ModeNames, LineEnding: LineEnding_LF, PreserveANSI: true},
		},
	}
}

var extPort = newExtensionPort(func(mode *serial.Mode) (serial.Port, error) {
	return openSerialPort(serialPortPath, mode)
})

func openSerialPort(path string, mode *serial.Mode) (serial.Port, error) {
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()

	port, err := serial.Open(path, mode)
	if err != nil {
		return nil, err
	}
	setCloseOnExecFromFd3()
	return port, nil
}

func setCloseOnExecFromFd3() {
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		serialLogger.Warn().Err(err).Msg("cannot list descriptors to set close-on-exec")
		return
	}
	for _, e := range entries {
		if fd, err := strconv.Atoi(e.Name()); err == nil && fd > 2 {
			unix.CloseOnExec(fd)
		}
	}
}

func (e *extensionPort) activate(extension string) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	previous, wasOpen := e.extension, e.port != nil
	e.deactivate()

	err := e.start(extension)
	if err != nil && wasOpen {
		_ = e.start(previous)
	}
	return err
}

func (e *extensionPort) start(extension string) error {
	mode := defaultMode
	if extension == "serial-console" {
		mode = e.settings.mode
	}
	port, err := e.open(mode)
	if err != nil {
		serialLogger.Error().
			Err(err).
			Str("path", serialPortPath).
			Str("extension", extension).
			Interface("mode", mode).
			Msg("Error opening serial port")
		return err
	}
	e.port = port
	e.extension = extension
	serialPortTracker.Opened(*mode)

	stop := make(chan struct{})
	e.stop = stop

	switch extension {
	case "atx-power":
		link := startATXLink()
		e.atx = link
		e.readerDone = startPortReader(func() { runATXControl(port, stop, link) })
	case "dc-power":
		registerDCMetrics()
		e.readerDone = startPortReader(func() { runDCControl(port, stop) })
	case "serial-console":
		e.broker = NewConsoleBroker(e.sink, e.settings.norm)
		e.broker.Start()
		e.mux = NewSerialMux(port, e.broker)
		e.mux.SetEchoEnabled(e.settings.echo)
		e.mux.Start()
		e.readerDone = e.mux.readerDone
	}
	return nil
}

func (e *extensionPort) active(extension string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.port != nil && e.extension == extension
}

func (e *extensionPort) deactivate() {
	if e.port == nil {
		return
	}
	close(e.stop)
	if e.mux != nil {
		e.mux.Close()
		e.broker.Close()
	}
	e.port.Close()
	serialPortTracker.Closed()
	if e.readerDone != nil {
		<-e.readerDone
	}
	if e.atx != nil {
		e.atx.stop()
	}
	e.port, e.stop, e.readerDone, e.mux, e.broker, e.atx = nil, nil, nil, nil, nil, nil
}

func startPortReader(run func()) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		run()
	}()
	return done
}

func (e *extensionPort) write(data []byte) error {
	e.mu.Lock()
	port := e.port
	e.mu.Unlock()

	if port == nil {
		return errSerialPortClosed
	}
	_, err := port.Write(data)
	return err
}

// configuredMode is the line settings of the saved Serial Console settings.
func (e *extensionPort) configuredMode() serial.Mode {
	e.mu.Lock()
	defer e.mu.Unlock()
	return *e.settings.mode
}

// consolePortLocked is the port while the Serial Console extension owns it.
// Network clients get no further than this: after another extension takes the
// UART they must not change its line settings or send it a break.
func (e *extensionPort) consolePortLocked() (serial.Port, error) {
	if e.port == nil {
		return nil, errSerialPortClosed
	}
	if e.extension != "serial-console" {
		return nil, errNotSerialConsole
	}
	return e.port, nil
}

// setLineMode changes the UART line settings without touching the saved
// Serial Console settings, e.g. for an RFC 2217 client's session.
func (e *extensionPort) setLineMode(mode *serial.Mode) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	if _, err := e.consolePortLocked(); err != nil {
		return err
	}
	if err := e.port.SetMode(mode); err != nil {
		return err
	}
	serialPortTracker.SetMode(*mode)
	return nil
}

// sendBreak holds the TX line low for d.
func (e *extensionPort) sendBreak(d time.Duration) error {
	e.mu.Lock()
	port, err := e.consolePortLocked()
	e.mu.Unlock()

	if err != nil {
		return err
	}
	return port.Break(d)
}

func (e *extensionPort) console() (*SerialMux, *ConsoleBroker) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.mux, e.broker
}

func (e *extensionPort) setConsoleSettings(settings consoleSettings) {
	e.mu.Lock()
	defer e.mu.Unlock()

	e.settings = settings
	e.settings.keepLineMode = false
	if e.mux == nil {
		return
	}
	if !settings.keepLineMode {
		if err := e.port.SetMode(settings.mode); err == nil {
			serialPortTracker.SetMode(*settings.mode)
		}
	}
	e.mux.SetEchoEnabled(settings.echo)
	e.broker.SetNormOptions(settings.norm)
}

func (e *extensionPort) attachSink(sink Sink) {
	e.mu.Lock()
	e.sink = sink
	broker := e.broker
	if broker != nil {
		broker.SetSink(sink)
	}
	e.mu.Unlock()

	if broker != nil {
		broker.Enqueue(consoleEvent{kind: evRX, data: []byte("[serial attached]\n")})
	}
}

func (e *extensionPort) detachSink(sink Sink) {
	e.mu.Lock()
	defer e.mu.Unlock()

	if e.sink == sink {
		e.sink = nil
	}
	if e.broker != nil {
		e.broker.ClearSink(sink)
	}
}
