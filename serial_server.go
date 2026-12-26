package kvm

import (
	"net/http"

	"github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/jetkvm/kvm/internal/serialnet"
	"go.bug.st/serial"
)

// Network access to the extension port UART (jetkvm/kvm#1520). The server
// lives in internal/serialnet; this file connects it to the port, the
// Serial Console settings and the web server. UART reads reach it through
// serialRx, which SerialMux's reader feeds, so the mux stays the only reader
// and writer of the port.

// normalizeNetwork fills in defaults for settings files written before
// network access existed.
func (s *SerialSettings) normalizeNetwork() {
	n := serialNetworkSettingsFrom(*s)
	n.Normalize()
	s.NetworkMode, s.Ser2NetPort, s.Ser2NetProtocol, s.NetworkMaxClients = n.Mode, n.Port, n.Protocol, n.MaxClients
}

func (s *SerialSettings) validateNetwork() error {
	return serialNetworkSettingsFrom(*s).Validate()
}

func serialNetworkSettingsFrom(s SerialSettings) serialnet.Settings {
	return serialnet.Settings{
		Mode:       s.NetworkMode,
		Port:       s.Ser2NetPort,
		Protocol:   s.Ser2NetProtocol,
		MaxClients: s.NetworkMaxClients,
	}
}

var (
	serialRx      = serialnet.NewHub()
	serialNetwork = newDeviceSerialNetServer(serialRx)
)

// newDeviceSerialNetServer wires the server to the extension port. The web
// server takes RPCs before initSerialPort runs, so this can't wait for it.
func newDeviceSerialNetServer(hub *serialnet.Hub) *serialnet.Server {
	return serialnet.NewServer(hub, serialNetworkDeps())
}

// serialNetworkDeps wires the network console to the device. The TCP listener
// is opened through the same gate as the web UI, so disabling local network
// access also closes off the ser2net port to everything but tunnels.
func serialNetworkDeps() serialnet.Deps {
	return serialnet.Deps{
		Write: func(p []byte, source string) {
			if mux, _ := extPort.console(); mux != nil {
				mux.Enqueue(p, source, true, TXUser)
			}
		},
		LineMode:    extPort.configuredMode,
		SetLineMode: func(m serial.Mode) error { return extPort.setLineMode(&m) },
		SendBreak:   func() error { return extPort.sendBreak(serialnet.BreakDuration) },
		BindAddr:    getBindAddress,
		Listen:      listenWeb,
	}
}

func applySerialNetwork(settings SerialSettings) error {
	return serialNetwork.Apply(
		config.ActiveExtension == "serial-console",
		serialNetworkSettingsFrom(settings),
	)
}

func mountSerialConsole() error {
	serialSettingsMu.Lock()
	defer serialSettingsMu.Unlock()
	return mountSerialConsoleLocked()
}

// mountSerialConsoleLocked requires serialSettingsMu: a save between reading
// the settings and applying them would otherwise be undone, leaving network
// access on after it was turned off.
func mountSerialConsoleLocked() error {
	// Load the stored UART settings now rather than when the UI next opens,
	// so a network client gets the configured line settings after boot.
	settings, err := loadSerialSettingsLocked(serialSettingsPath, true)
	if err != nil {
		serialLogger.Warn().Err(err).Msg("failed to load serial settings; using defaults")
	}
	if err := applySerialNetwork(settings); err != nil {
		serialLogger.Error().Err(err).Msg("failed to start serial network access")
		return err
	}
	return nil
}

func unmountSerialConsole() error {
	serialNetwork.Stop()
	return nil
}

func rpcGetSerialNetworkStatus() (serialnet.Status, error) {
	return serialNetwork.Status(), nil
}

// handleSerialWebSocket backs the /serial web console: binary frames carry
// raw UART bytes in both directions.
func handleSerialWebSocket(c *gin.Context) {
	if st := serialNetwork.Status(); st.Mode != serialnet.ModeWeb || !st.Running {
		c.JSON(http.StatusNotFound, gin.H{"error": "Serial web console is not enabled"})
		return
	}

	// Default options: the Origin must match the Host, since the auth
	// cookie would otherwise let any page open the UART.
	ws, err := websocket.Accept(c.Writer, c.Request, nil)
	if err != nil {
		serialLogger.Warn().Err(err).Msg("failed to accept serial websocket")
		return
	}
	defer func() { _ = ws.CloseNow() }()

	// The socket outlives the request, so it keeps checking the login that
	// opened it, the way the signaling socket does.
	token, _ := c.Cookie(localAuthCookieName(c.Request))
	host := c.Request.Host
	serialNetwork.ServeWeb(c.Request.Context(), ws, c.ClientIP(), serialnet.WebAuth{
		Valid:    func() bool { return localSignalingRejection(token, host) == 0 },
		Activity: recordLocalAuthActivity,
	})
}
