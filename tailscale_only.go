package kvm

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"sync"

	"github.com/jetkvm/kvm/internal/tailscale"
)

type TailscaleOnlyAccess struct {
	Enabled          bool `json:"enabled"`
	ThroughTailscale bool `json:"throughTailscale"`
}

var errTailscaleOnlyAccessOn = errors.New(`turn off "Web Interface Through Tailscale Only" first`)

type webConnGate struct {
	mu            sync.Mutex
	conns         map[*webConn]struct{}
	throughTunnel func(local, remote netip.Addr) bool
}

type webConn struct {
	net.Conn
	gate *webConnGate
}

type gatedListener struct {
	net.Listener
	gate *webConnGate
}

var webGate = &webConnGate{
	conns:         map[*webConn]struct{}{},
	throughTunnel: tailscale.ThroughTunnel,
}

func listenWeb(address string) (net.Listener, error) {
	ln, err := net.Listen("tcp", address)
	if err != nil {
		return nil, err
	}
	return &gatedListener{Listener: ln, gate: webGate}, nil
}

func (l *gatedListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if admitted := l.gate.open(conn); admitted != nil {
			return admitted, nil
		}
		_ = conn.Close()
	}
}

func (c *webConn) Close() error {
	c.gate.mu.Lock()
	delete(c.gate.conns, c)
	c.gate.mu.Unlock()
	return c.Conn.Close()
}

func (g *webConnGate) open(conn net.Conn) *webConn {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.admits(conn.LocalAddr(), conn.RemoteAddr()) {
		return nil
	}
	admitted := &webConn{Conn: conn, gate: g}
	g.conns[admitted] = struct{}{}
	return admitted
}

func (g *webConnGate) admits(local, remote net.Addr) bool {
	if !config.TailscaleOnlyAccess {
		return true
	}
	return g.throughTunnel(addrOf(local.String()), addrOf(remote.String()))
}

func (g *webConnGate) requestThroughTailscale(r *http.Request) bool {
	local, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	return ok && g.throughTunnel(addrOf(local.String()), addrOf(r.RemoteAddr))
}

func (g *webConnGate) setTailscaleOnly(enabled bool) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	previous := config.TailscaleOnlyAccess
	config.TailscaleOnlyAccess = enabled
	if err := SaveConfig(); err != nil {
		config.TailscaleOnlyAccess = previous
		return fmt.Errorf("failed to save config: %w", err)
	}
	for conn := range g.conns {
		if !g.admits(conn.LocalAddr(), conn.RemoteAddr()) {
			delete(g.conns, conn)
			_ = conn.Conn.Close()
		}
	}
	return nil
}

func (g *webConnGate) enabled() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return config.TailscaleOnlyAccess
}

var tailscaleOnlyDisplayEntryMu sync.Mutex

func updateTailscaleOnlyDisplayEntry() {
	tailscaleOnlyDisplayEntryMu.Lock()
	defer tailscaleOnlyDisplayEntryMu.Unlock()
	if webGate.enabled() {
		_, _ = nativeInstance.UIObjShow("menu_btn_advanced_tailscale_only")
	} else {
		_, _ = nativeInstance.UIObjHide("menu_btn_advanced_tailscale_only")
	}
}

func addrOf(hostPort string) netip.Addr {
	addrPort, err := netip.ParseAddrPort(hostPort)
	if err != nil {
		return netip.Addr{}
	}
	return addrPort.Addr().Unmap()
}

func tailscaleOnlyAccessFor(session *Session) TailscaleOnlyAccess {
	return TailscaleOnlyAccess{
		Enabled:          config.TailscaleOnlyAccess,
		ThroughTailscale: session != nil && session.throughTailscale,
	}
}

func tailscaleConnectedLocked() bool {
	if !config.TailscaleEnabled || tailscaleNode == nil {
		return false
	}
	status := tailscaleNode.Status()
	return status.Running && status.Self != nil && len(status.Self.TailscaleIPs) > 0
}

func rpcGetTailscaleOnlyAccess(session *Session) (TailscaleOnlyAccess, error) {
	return tailscaleOnlyAccessFor(session), nil
}

func rpcSetTailscaleOnlyAccess(session *Session, enabled bool) (TailscaleOnlyAccess, error) {
	err := setTailscaleOnlyAccess(session, enabled)
	return tailscaleOnlyAccessFor(session), err
}

func setTailscaleOnlyAccess(session *Session, enabled bool) error {
	ensureConfigLoaded()
	tailscaleMu.Lock()
	defer tailscaleMu.Unlock()

	if enabled {
		if session == nil || !session.throughTailscale {
			return errors.New("open the web interface through Tailscale to turn this on")
		}
		if !tailscaleConnectedLocked() {
			return errors.New("tailscale is not connected")
		}
		if config.LocalLoopbackOnly {
			return errors.New("turn off loopback-only mode first")
		}
	}
	if err := webGate.setTailscaleOnly(enabled); err != nil {
		return err
	}
	tailscaleLogger.Info().Bool("enabled", enabled).Msg("web interface through Tailscale only changed")
	if session := currentSession; session != nil {
		writeJSONRPCEvent("tailscaleOnlyAccess", tailscaleOnlyAccessFor(session), session)
	}
	requestDisplayUpdate(false, "tailscale_only_access_changed")
	return nil
}

func turnOffTailscaleOnlyAccessOnDisplay() {
	if err := setTailscaleOnlyAccess(nil, false); err != nil {
		nativeLogger.Warn().Err(err).Msg("failed to turn off web interface through Tailscale only")
		return
	}
	nativeInstance.SwitchToScreenIf("menu_advanced_screen", []string{"tailscale_only_screen"})
}
