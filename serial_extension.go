package kvm

import (
	"errors"
	"os"
	"strconv"
	"syscall"

	"github.com/jetkvm/kvm/internal/sync"
	"go.bug.st/serial"
	"golang.org/x/sys/unix"
)

var errSerialPortClosed = errors.New("serial port is not open")

type consoleSettings struct {
	mode *serial.Mode
	echo bool
	norm NormalizationOptions
}

type extensionPort struct {
	open func(mode *serial.Mode) (serial.Port, error)

	mu         sync.Mutex
	port       serial.Port
	extension  string
	started    bool // extension lifecycle is running (may hold no serial port)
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

	// Track lifecycle ownership rather than "is a port open": the HDMI switch
	// extension is active while holding no serial port, and a failed change
	// must still restore it.
	previous, wasStarted := e.extension, e.started
	e.deactivate()

	if err := e.start(extension); err != nil {
		// Restore by ownership, not by name: a concurrent activation can
		// deactivate the extension another caller already started, including
		// the same one, so skipping the restore when the names match would
		// leave the console stopped even though the other call succeeded.
		if wasStarted {
			_ = e.start(previous)
		}
		return err
	}
	return nil
}

func (e *extensionPort) start(extension string) error {
	if extension == "" {
		// Unloading leaves nothing to start, so it must not open the serial
		// port: a network-only extension has to stay unloadable when the port
		// cannot be opened.
		e.extension = ""
		e.started = true
		return nil
	}
	if extension == "hdmi-switch" {
		// The HDMI switch extension talks to the switch over the network,
		// so it does not own the serial port: skip opening it entirely.
		e.extension = extension
		e.started = true
		return mountHdmiSwitchControl()
	}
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
	e.started = true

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
	// Lifecycle ownership, not "port open": the HDMI switch extension owns
	// the active extension while holding no serial port.
	return e.started && e.extension == extension
}

func (e *extensionPort) deactivate() {
	e.started = false
	if e.extension == "hdmi-switch" {
		// Network extension: no serial port was opened, but its poller
		// still needs to be stopped before the next extension starts.
		_ = unmountHdmiSwitchControl()
		e.extension = ""
	}
	if e.port == nil {
		return
	}
	close(e.stop)
	if e.mux != nil {
		e.mux.Close()
		e.broker.Close()
	}
	e.port.Close()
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

func (e *extensionPort) console() (*SerialMux, *ConsoleBroker) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.mux, e.broker
}

func (e *extensionPort) setConsoleSettings(settings consoleSettings) {
	e.mu.Lock()
	defer e.mu.Unlock()

	e.settings = settings
	if e.mux == nil {
		return
	}
	_ = e.port.SetMode(settings.mode)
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
