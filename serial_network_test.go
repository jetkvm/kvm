package kvm

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jetkvm/kvm/internal/serialnet"
	"github.com/pion/webrtc/v4"
	"go.bug.st/serial"
)

// modeRecordingPort is a fake UART that records what is done to its line
// settings and break line.
type modeRecordingPort struct {
	*fakeSerialPort

	mu          sync.Mutex
	modes       []serial.Mode
	breaks      int
	failSetMode int // how many SetMode calls to fail
}

func (p *modeRecordingPort) SetMode(m *serial.Mode) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.failSetMode > 0 {
		p.failSetMode--
		return errors.New("SetMode failed")
	}
	p.modes = append(p.modes, *m)
	return nil
}

func (p *modeRecordingPort) Break(time.Duration) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.breaks++
	return nil
}

func (p *modeRecordingPort) setModes() []serial.Mode {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]serial.Mode(nil), p.modes...)
}

func (p *modeRecordingPort) breakCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.breaks
}

// useRecordingExtensionPort swaps in a UART that records line settings and
// breaks, points the saved settings at a temporary file, and puts every
// global the serial code touches back afterwards.
func useRecordingExtensionPort(t *testing.T) func() *modeRecordingPort {
	t.Helper()

	var mu sync.Mutex
	var ports []*modeRecordingPort
	originalPort := extPort
	extPort = newExtensionPort(func(*serial.Mode) (serial.Port, error) {
		p := &modeRecordingPort{fakeSerialPort: newFakeSerialPort()}
		mu.Lock()
		defer mu.Unlock()
		ports = append(ports, p)
		return p, nil
	})

	originalPath := serialSettingsPath
	originalDeviceConfig, originalDeviceConfigPath := config, configPath
	serialSettingsPath = filepath.Join(t.TempDir(), "serialSettings.json")
	config = &Config{}
	// Saving the device config fails, as on a machine without /userdata.
	configPath = filepath.Join(t.TempDir(), "no-such-dir", "kvm_config.json")

	t.Cleanup(func() {
		serialNetwork.Stop()
		_ = extPort.activate("")
		extPort = originalPort
		serialSettingsPath = originalPath
		config, configPath = originalDeviceConfig, originalDeviceConfigPath
	})

	return func() *modeRecordingPort {
		mu.Lock()
		defer mu.Unlock()
		return ports[len(ports)-1]
	}
}

func validSerialSettings() SerialSettings {
	s := defaultSerialSettings
	s.BaudRate, s.DataBits, s.Parity, s.StopBits = 9600, 8, "none", "1"
	s.normalizeNetwork()
	return s
}

func TestNetworkClientsCannotUsePortAfterAnotherExtensionTakesIt(t *testing.T) {
	current := useRecordingExtensionPort(t)

	if err := extPort.activate("serial-console"); err != nil {
		t.Fatal(err)
	}
	console := current()
	if err := extPort.setLineMode(&serial.Mode{BaudRate: 19200, DataBits: 8}); err != nil {
		t.Fatalf("the console's own line settings change failed: %v", err)
	}
	if err := extPort.sendBreak(time.Millisecond); err != nil || console.breakCount() != 1 {
		t.Fatalf("break = %v after %d breaks", err, console.breakCount())
	}

	// The ATX extension takes the UART; a network client that is still
	// connected must not reach it.
	if err := extPort.activate("atx-power"); err != nil {
		t.Fatal(err)
	}
	atx := current()
	if err := extPort.setLineMode(&serial.Mode{BaudRate: 9600, DataBits: 8}); err != errNotSerialConsole {
		t.Fatalf("setLineMode on the ATX port returned %v", err)
	}
	if err := extPort.sendBreak(time.Millisecond); err != errNotSerialConsole {
		t.Fatalf("sendBreak on the ATX port returned %v", err)
	}
	if modes := atx.setModes(); len(modes) != 0 || atx.breakCount() != 0 {
		t.Fatalf("the ATX port was changed: modes %v, %d breaks", modes, atx.breakCount())
	}
}

func TestRejectedSerialSettingsAreNotSaved(t *testing.T) {
	useRecordingExtensionPort(t)

	for name, mutate := range map[string]func(*SerialSettings){
		"parity":    func(s *SerialSettings) { s.Parity = "sometimes" },
		"stop bits": func(s *SerialSettings) { s.StopBits = "3" },
		"port":      func(s *SerialSettings) { s.Ser2NetPort = 80 },
		"VNC port":  func(s *SerialSettings) { s.Ser2NetPort = vncPort },
	} {
		s := validSerialSettings()
		s.NetworkMode = serialnet.ModeSer2Net
		mutate(&s)
		if err := setSerialSettings(s); err == nil {
			t.Errorf("%s: invalid settings were accepted", name)
		}
		if _, err := os.Stat(serialSettingsPath); !os.IsNotExist(err) {
			t.Errorf("%s: a rejected update left a settings file behind (%v)", name, err)
		}
	}

	// A valid update is saved, and survives a reload.
	s := validSerialSettings()
	s.NetworkMode = serialnet.ModeWeb
	if err := setSerialSettings(s); err != nil {
		t.Fatal(err)
	}
	got, err := getSerialSettings(serialSettingsPath)
	if err != nil || got.NetworkMode != serialnet.ModeWeb || got.BaudRate != 9600 {
		t.Fatalf("reloaded %+v, %v", got, err)
	}
}

func TestReadingSerialSettingsKeepsAClientsLineMode(t *testing.T) {
	current := useRecordingExtensionPort(t)
	if err := extPort.activate("serial-console"); err != nil {
		t.Fatal(err)
	}
	port := current()

	saved := validSerialSettings()
	if err := setSerialSettings(saved); err != nil {
		t.Fatal(err)
	}
	// An RFC 2217 client changes the baud rate for its session.
	clientMode := serial.Mode{BaudRate: 115200, DataBits: 8}
	if err := extPort.setLineMode(&clientMode); err != nil {
		t.Fatal(err)
	}
	before := len(port.setModes())

	// Opening the settings page reads them; that must not undo the client's.
	if _, err := getSerialSettings(serialSettingsPath); err != nil {
		t.Fatal(err)
	}
	modes := port.setModes()
	if len(modes) != before {
		t.Fatalf("reading the settings changed the line settings: %v", modes[before:])
	}
	if modes[len(modes)-1].BaudRate != 115200 {
		t.Fatalf("line settings are %+v, want the client's 115200", modes[len(modes)-1])
	}

	// So does saving a setting that has nothing to do with the line.
	echo := saved
	echo.EnableEcho = !saved.EnableEcho
	if err := setSerialSettings(echo); err != nil {
		t.Fatal(err)
	}
	if modes = port.setModes(); len(modes) != before {
		t.Fatalf("saving the echo option changed the line settings: %v", modes[before:])
	}

	// Changing the line settings themselves does apply them.
	faster := saved
	faster.BaudRate = 57600
	if err := setSerialSettings(faster); err != nil {
		t.Fatal(err)
	}
	if modes = port.setModes(); modes[len(modes)-1].BaudRate != 57600 {
		t.Fatalf("line settings are %+v after changing the baud rate", modes[len(modes)-1])
	}
	if err := setSerialSettings(saved); err != nil {
		t.Fatal(err)
	}

	// Mounting the console applies the saved ones, as at boot.
	if _, err := loadSerialSettings(serialSettingsPath, true); err != nil {
		t.Fatal(err)
	}
	modes = port.setModes()
	if modes[len(modes)-1].BaudRate != 9600 {
		t.Fatalf("line settings are %+v after loading, want the saved 9600", modes[len(modes)-1])
	}
}

func TestExtensionSwitchStartsAndStopsNetworkAccessWhetherOrNotConfigSaves(t *testing.T) {
	useRecordingExtensionPort(t)

	// Every config save fails here; the network side must not depend on it.
	web := validSerialSettings()
	web.NetworkMode = serialnet.ModeWeb
	if err := setSerialSettings(web); err != nil {
		t.Fatal(err)
	}

	_ = rpcSetActiveExtension("serial-console")
	if !extPort.active("serial-console") || !serialNetwork.Status().Running {
		t.Fatalf("the console is not serving after the switch: %+v", serialNetwork.Status())
	}

	_ = rpcSetActiveExtension("atx-power")
	if !extPort.active("atx-power") {
		t.Fatal("the ATX extension is not active")
	}
	if st := serialNetwork.Status(); st.Running || len(st.Clients) != 0 {
		t.Fatalf("network access outlived the console: %+v", st)
	}
}

func TestSavingAgainRetriesLineSettingsThatFailedToApply(t *testing.T) {
	current := useRecordingExtensionPort(t)
	if err := extPort.activate("serial-console"); err != nil {
		t.Fatal(err)
	}
	port := current()
	if err := setSerialSettings(validSerialSettings()); err != nil {
		t.Fatal(err)
	}

	faster := validSerialSettings()
	faster.BaudRate = 57600
	port.mu.Lock()
	port.failSetMode = 1
	port.mu.Unlock()
	if err := setSerialSettings(faster); err == nil {
		t.Fatal("a failure to apply the line settings was not reported")
	}

	// Reading the settings neither fails nor retries.
	before := len(port.setModes())
	if _, err := getSerialSettings(serialSettingsPath); err != nil || len(port.setModes()) != before {
		t.Fatalf("read: %v, modes %v", err, port.setModes())
	}

	if err := setSerialSettings(faster); err != nil {
		t.Fatal(err)
	}
	modes := port.setModes()
	if len(modes) != before+1 || modes[len(modes)-1].BaudRate != 57600 {
		t.Fatalf("saving again did not retry: %v", modes)
	}
}

// useLoopbackSerialNetwork swaps the network console for one wired as on the
// device, but listening on loopback.
func useLoopbackSerialNetwork(t *testing.T) {
	t.Helper()
	original := serialNetwork
	deps := serialNetworkDeps()
	deps.BindAddr = func(int) string { return "127.0.0.1:0" }
	serialNetwork = serialnet.NewServer(serialRx, deps)
	t.Cleanup(func() {
		serialNetwork.Stop()
		serialNetwork = original
	})
}

func serveSer2Net(t *testing.T, protocol string) SerialSettings {
	t.Helper()
	s := validSerialSettings()
	s.NetworkMode, s.Ser2NetProtocol, s.NetworkMaxClients = serialnet.ModeSer2Net, protocol, 4
	if err := extPort.activate("serial-console"); err != nil {
		t.Fatal(err)
	}
	config.ActiveExtension = "serial-console"
	if err := setSerialSettings(s); err != nil {
		t.Fatal(err)
	}
	return s
}

func dialSerialNetwork(t *testing.T) net.Conn {
	t.Helper()
	conn, err := net.Dial("tcp", serialNetwork.Status().ListenAddress)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	return conn
}

func waitFor(t *testing.T, what string, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !done() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func expectClosed(t *testing.T, conn net.Conn) {
	t.Helper()
	var timeout net.Error
	if _, err := io.Copy(io.Discard, conn); errors.As(err, &timeout) && timeout.Timeout() {
		t.Fatal("the connection was left open")
	}
}

func TestDisablingLocalAccessClosesTheSerialNetworkPort(t *testing.T) {
	useRecordingExtensionPort(t)
	configPath = filepath.Join(t.TempDir(), "kvm_config.json")
	originalTunnel := webGate.throughTunnel
	webGate.throughTunnel = func(netip.Addr, netip.Addr) bool { return false }
	t.Cleanup(func() { webGate.throughTunnel = originalTunnel })
	useLoopbackSerialNetwork(t)
	serveSer2Net(t, serialnet.ProtocolRaw)

	clients := func(n int) func() bool {
		return func() bool { return len(serialNetwork.Status().Clients) == n }
	}
	connected := dialSerialNetwork(t)
	waitFor(t, "the client", clients(1))

	if err := webGate.setLocalAccess(false); err != nil {
		t.Fatal(err)
	}
	expectClosed(t, connected)
	waitFor(t, "the client to go", clients(0))
	expectClosed(t, dialSerialNetwork(t))
	if n := len(serialNetwork.Status().Clients); n != 0 {
		t.Fatalf("%d clients were admitted with local access disabled", n)
	}

	if err := webGate.setLocalAccess(true); err != nil {
		t.Fatal(err)
	}
	dialSerialNetwork(t)
	waitFor(t, "a client once local access is back", clients(1))
}

func TestSavingLineSettingsEndsAClientsOverride(t *testing.T) {
	current := useRecordingExtensionPort(t)
	useLoopbackSerialNetwork(t)
	saved := serveSer2Net(t, serialnet.ProtocolRFC2217)
	port := current()

	conn := dialSerialNetwork(t)
	r := bufio.NewReader(conn)
	// send writes an RFC 2217 request and waits for the server's reply to it.
	send := func(command byte, value ...byte) {
		t.Helper()
		const iac, sb, se, comPort = 255, 250, 240, 44
		request := append([]byte{iac, sb, comPort, command}, value...)
		if _, err := conn.Write(append(request, iac, se)); err != nil {
			t.Fatal(err)
		}
		var seen []byte
		for !bytes.Contains(seen, []byte{iac, sb, comPort, command + 100}) {
			b, err := r.ReadByte()
			if err != nil {
				t.Fatal(err)
			}
			seen = append(seen, b)
		}
	}
	last := func() serial.Mode {
		modes := port.setModes()
		return modes[len(modes)-1]
	}

	send(1, 0, 0, 0x4b, 0x00) // SET-BAUDRATE 19200
	if got := last(); got.BaudRate != 19200 {
		t.Fatalf("client's line settings are %+v", got)
	}
	// A save that the UART refuses leaves the client's settings in effect,
	// and the client is still told so.
	saved.BaudRate = 57600
	port.mu.Lock()
	port.failSetMode = 1
	port.mu.Unlock()
	if err := setSerialSettings(saved); err == nil {
		t.Fatal("a failure to apply the line settings was not reported")
	}
	send(1, 0, 0, 0, 0) // SET-BAUDRATE 0 asks for the current rate
	reported := make([]byte, 4)
	if _, err := io.ReadFull(r, reported); err != nil {
		t.Fatal(err)
	}
	if want := []byte{0, 0, 0x4b, 0x00}; !bytes.Equal(reported, want) {
		t.Fatalf("reported baud rate % x, want % x (19200)", reported, want)
	}

	if err := setSerialSettings(saved); err != nil {
		t.Fatal(err)
	}
	send(2, 7) // SET-DATASIZE 7
	if got := last(); got.BaudRate != 57600 || got.DataBits != 7 {
		t.Fatalf("line settings are %+v, want the saved 57600 with 7 data bits", got)
	}

	// Let the session finish restoring the saved settings before the test
	// puts the globals back.
	applied := len(port.setModes())
	_ = conn.Close()
	waitFor(t, "the session to end", func() bool { return len(port.setModes()) > applied })
}

func TestSavingAgainRetriesAFailedRestoreAfterAClientsSession(t *testing.T) {
	current := useRecordingExtensionPort(t)
	if err := extPort.activate("serial-console"); err != nil {
		t.Fatal(err)
	}
	port := current()
	saved := validSerialSettings()
	if err := setSerialSettings(saved); err != nil {
		t.Fatal(err)
	}
	configured := extPort.configuredMode()
	if err := extPort.setLineMode(&serial.Mode{BaudRate: 19200, DataBits: 8}); err != nil {
		t.Fatal(err)
	}
	port.mu.Lock()
	port.failSetMode = 1
	port.mu.Unlock()
	if err := extPort.setLineMode(&configured); err == nil {
		t.Fatal("the restore did not fail")
	}

	if err := setSerialSettings(saved); err != nil {
		t.Fatal(err)
	}
	if modes := port.setModes(); modes[len(modes)-1] != configured {
		t.Fatalf("saving again did not restore the line settings: %v", modes)
	}
}

func TestAClientsChangeAfterAFailedSaveSurvivesAnUnrelatedSave(t *testing.T) {
	current := useRecordingExtensionPort(t)
	if err := extPort.activate("serial-console"); err != nil {
		t.Fatal(err)
	}
	port := current()
	saved := validSerialSettings()
	if err := setSerialSettings(saved); err != nil {
		t.Fatal(err)
	}
	saved.BaudRate = 57600
	port.mu.Lock()
	port.failSetMode = 1
	port.mu.Unlock()
	if err := setSerialSettings(saved); err == nil {
		t.Fatal("the failure was not reported")
	}
	if err := extPort.setLineMode(&serial.Mode{BaudRate: 19200, DataBits: 8}); err != nil {
		t.Fatal(err)
	}
	before := len(port.setModes())

	saved.EnableEcho = !saved.EnableEcho
	if err := setSerialSettings(saved); err != nil {
		t.Fatal(err)
	}
	if modes := port.setModes(); len(modes) != before {
		t.Fatalf("an unrelated save undid the client's line settings: %v", modes[before:])
	}
}

func TestSettingsCannotBeSavedWhileNetworkAccessIsStarting(t *testing.T) {
	for name, start := range map[string]func(){
		"boot":             func() { _ = mountSerialConsole() },
		"extension switch": func() { _ = rpcSetActiveExtension("serial-console") },
	} {
		t.Run(name, func(t *testing.T) {
			useRecordingExtensionPort(t)
			original := serialNetwork
			starting, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			deps := serialNetworkDeps()
			deps.BindAddr = func(int) string { return "127.0.0.1:0" }
			deps.Listen = func(address string) (net.Listener, error) {
				once.Do(func() {
					close(starting)
					<-release
				})
				return net.Listen("tcp", address)
			}
			serialNetwork = serialnet.NewServer(serialRx, deps)
			t.Cleanup(func() {
				serialNetwork.Stop()
				serialNetwork = original
			})

			enabled := validSerialSettings()
			enabled.NetworkMode = serialnet.ModeSer2Net
			config.ActiveExtension = "atx-power"
			if err := setSerialSettings(enabled); err != nil {
				t.Fatal(err)
			}
			if name == "boot" {
				config.ActiveExtension = "serial-console"
				if err := extPort.activate("serial-console"); err != nil {
					t.Fatal(err)
				}
			}

			started := make(chan struct{})
			go func() { start(); close(started) }()
			<-starting

			disabled := enabled
			disabled.NetworkMode = serialnet.ModeDisabled
			saved := make(chan error, 1)
			go func() { saved <- setSerialSettings(disabled) }()
			select {
			case err := <-saved:
				t.Errorf("a save finished while network access was starting: %v", err)
			case <-time.After(100 * time.Millisecond):
			}
			// The save must not even have replaced the file yet.
			if file, err := os.ReadFile(serialSettingsPath); err != nil || !bytes.Contains(file, []byte(`"ser2net"`)) {
				t.Errorf("settings file changed during the start: %v", err)
			}

			close(release)
			<-started
			if err := <-saved; err != nil {
				t.Fatal(err)
			}
			if st := serialNetwork.Status(); st.Running {
				t.Fatalf("network access is on after being turned off: %+v", st)
			}
		})
	}
}

func TestDockedTerminalDoesNotAnswerForANetworkClient(t *testing.T) {
	current := useRecordingExtensionPort(t)
	useLoopbackSerialNetwork(t)
	serveSer2Net(t, serialnet.ProtocolRaw)
	port := current()

	// What the web UI's terminal sends over its data channel.
	fromDocked := func(data string) {
		t.Helper()
		encoded, err := json.Marshal(data)
		if err != nil {
			t.Fatal(err)
		}
		msg, err := json.Marshal(DCMsg{Type: "serial", Data: encoded})
		if err != nil {
			t.Fatal(err)
		}
		handleSerialChannelMessage(webrtc.DataChannelMessage{IsString: true, Data: msg})
	}
	written := func() string {
		port.fakeSerialPort.mu.Lock()
		defer port.fakeSerialPort.mu.Unlock()
		return port.written.String()
	}
	const report = "\x1b[24;80R"

	// Alone, it is the terminal the target is talking to.
	fromDocked(report)
	waitFor(t, "the reply with no network client", func() bool { return written() == report })

	conn := dialSerialNetwork(t)
	waitFor(t, "the client", serialNetwork.HasClients)
	fromDocked(report)
	fromDocked("ls\r")
	// Typing still gets through; the reply queued before it did not.
	waitFor(t, "typed input", func() bool { return strings.HasSuffix(written(), "ls\r") })
	if got := written(); got != report+"ls\r" {
		t.Fatalf("UART got %q", got)
	}

	_ = conn.Close()
	waitFor(t, "the client to leave", func() bool { return !serialNetwork.HasClients() })
	fromDocked(report)
	waitFor(t, "the reply once it is alone again", func() bool { return written() == report+"ls\r"+report })
}
