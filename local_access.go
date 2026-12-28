package kvm

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"sync"

	"github.com/vishvananda/netlink"

	"github.com/jetkvm/kvm/internal/netbird"
	"github.com/jetkvm/kvm/internal/tailscale"
	"github.com/jetkvm/kvm/internal/wireguard"
)

type LocalAccess struct {
	Enabled       bool `json:"enabled"`
	RemoteSession bool `json:"remoteSession"`
}

type remoteWay string

const (
	remoteWayTailscale remoteWay = "tailscale"
	remoteWayNetbird   remoteWay = "netbird"
	remoteWayWireguard remoteWay = "wireguard"
	remoteWayCloud     remoteWay = "cloud"
)

var (
	errLocalAccessOff = errors.New(`turn on local network access first`)
	errLastRemoteWay  = errors.New(`turn on local network access first: this is the last remote way in`)
	errNotRemote      = errors.New("open the web interface through Tailscale, NetBird, WireGuard or JetKVM Cloud to turn this off")
	errNoRemoteWayIn  = errors.New("connect Tailscale, NetBird, WireGuard or JetKVM Cloud first")
	errLoopbackOnlyOn = errors.New("turn off loopback-only mode first")
)

var localAccessMu sync.Mutex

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
	throughTunnel: throughTunnel,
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

// NetConn returns the connection under the gate, so that a server can set
// socket options on it.
func (c *webConn) NetConn() net.Conn { return c.Conn }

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
	if !config.LocalAccessDisabled {
		return true
	}
	return g.throughTunnel(addrOf(local.String()), addrOf(remote.String()))
}

func (g *webConnGate) requestThroughTunnel(r *http.Request) bool {
	local, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	return ok && g.throughTunnel(addrOf(local.String()), addrOf(r.RemoteAddr))
}

func (g *webConnGate) setLocalAccess(enabled bool) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	previous := config.LocalAccessDisabled
	config.LocalAccessDisabled = !enabled
	if err := SaveConfig(); err != nil {
		config.LocalAccessDisabled = previous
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

func (g *webConnGate) localAccess() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return !config.LocalAccessDisabled
}

func throughTunnel(local, remote netip.Addr) bool {
	return slices.ContainsFunc([]string{tailscale.TunName, netbird.InterfaceName, wireguard.InterfaceName}, func(name string) bool {
		return throughLink(name, local, remote)
	})
}

func linkHolds(name string, holds func(netip.Addr) bool) (netlink.Link, bool) {
	nl, err := netlink.LinkByName(name)
	if err != nil {
		return nil, false
	}
	addrs, err := netlink.AddrList(nl, netlink.FAMILY_ALL)
	if err != nil {
		return nil, false
	}
	return nl, slices.ContainsFunc(addrs, func(addr netlink.Addr) bool {
		ip, ok := netip.AddrFromSlice(addr.IP)
		return ok && holds(ip.Unmap())
	})
}

func throughLink(name string, local, remote netip.Addr) bool {
	nl, ok := linkHolds(name, func(ip netip.Addr) bool { return ip == local.WithZone("") })
	if !ok {
		return false
	}
	if remote.Zone() != "" {
		return remote.Zone() == name
	}
	routes, err := netlink.RouteGetWithOptions(remote.AsSlice(), &netlink.RouteGetOptions{SrcAddr: local.AsSlice()})
	return err == nil && len(routes) > 0 && routes[0].LinkIndex == nl.Attrs().Index
}

func addrOf(hostPort string) netip.Addr {
	addrPort, err := netip.ParseAddrPort(hostPort)
	if err != nil {
		return netip.Addr{}
	}
	return addrPort.Addr().Unmap()
}

func (s *Session) remote() bool {
	return s != nil && (!s.local || s.throughTunnel)
}

var tailscaleLoggedIn = func() bool {
	tailscaleMu.Lock()
	defer tailscaleMu.Unlock()
	return tailscaleConnectedLocked()
}

func tailscaleConnectedLocked() bool {
	if !config.TailscaleEnabled || tailscaleNode == nil {
		return false
	}
	status := tailscaleNode.Status()
	if !status.Running || status.Self == nil {
		return false
	}
	_, ok := linkHolds(tailscale.TunName, func(ip netip.Addr) bool {
		return slices.Contains(status.Self.TailscaleIPs, ip.String())
	})
	return ok
}

var netbirdConnected = func() bool {
	netbirdMu.Lock()
	defer netbirdMu.Unlock()
	if netbirdNode == nil {
		return false
	}
	status := netbirdNode.Status()
	if status.State != netbird.StateConnected {
		return false
	}
	_, ok := linkHolds(netbird.InterfaceName, func(ip netip.Addr) bool { return ip.String() == status.IPv4 })
	return ok
}

var wireguardUp = func() bool {
	if !storedWireguardConfig().Enabled {
		return false
	}
	status := wireguardManager.Status()
	return status.Up && status.Error == ""
}

func cloudConnected() bool {
	return config.CloudToken != "" && config.CloudURL != "" && getCloudConnectionState() == CloudConnectionStateConnected
}

func remoteWaysIn() []remoteWay {
	var ways []remoteWay
	if tailscaleLoggedIn() {
		ways = append(ways, remoteWayTailscale)
	}
	if netbirdConnected() {
		ways = append(ways, remoteWayNetbird)
	}
	if wireguardUp() {
		ways = append(ways, remoteWayWireguard)
	}
	if cloudConnected() {
		ways = append(ways, remoteWayCloud)
	}
	return ways
}

func keepRemoteWayIn(way remoteWay) error {
	if !config.LocalAccessDisabled {
		return nil
	}
	if !slices.ContainsFunc(remoteWaysIn(), func(other remoteWay) bool { return other != way }) {
		return errLastRemoteWay
	}
	return nil
}

func localAccessFor(session *Session) LocalAccess {
	return LocalAccess{
		Enabled:       webGate.localAccess(),
		RemoteSession: session.remote(),
	}
}

func rpcGetLocalAccess(session *Session) (LocalAccess, error) {
	return localAccessFor(session), nil
}

func rpcSetLocalAccess(session *Session, enabled bool) (LocalAccess, error) {
	err := setLocalAccess(session, enabled)
	return localAccessFor(session), err
}

func setLocalAccess(session *Session, enabled bool) error {
	ensureConfigLoaded()
	localAccessMu.Lock()
	defer localAccessMu.Unlock()

	if !enabled {
		if !session.remote() {
			return errNotRemote
		}
		if len(remoteWaysIn()) == 0 {
			return errNoRemoteWayIn
		}
		if config.LocalLoopbackOnly {
			return errLoopbackOnlyOn
		}
	}
	if err := webGate.setLocalAccess(enabled); err != nil {
		return err
	}
	logger.Info().Bool("enabled", enabled).Msg("local network access changed")
	if session := currentSession; session != nil {
		writeJSONRPCEvent("localAccess", localAccessFor(session), session)
	}
	requestDisplayUpdate(false, "local_access_changed")
	return nil
}

var localAccessDisplayEntryMu sync.Mutex

func updateLocalAccessDisplayEntry() {
	localAccessDisplayEntryMu.Lock()
	defer localAccessDisplayEntryMu.Unlock()
	if webGate.localAccess() {
		_, _ = nativeInstance.UIObjHide("menu_btn_advanced_local_access")
	} else {
		_, _ = nativeInstance.UIObjShow("menu_btn_advanced_local_access")
	}
}

func turnOnLocalAccessOnDisplay() {
	if err := setLocalAccess(nil, true); err != nil {
		nativeLogger.Warn().Err(err).Msg("failed to turn on local network access")
		return
	}
	nativeInstance.SwitchToScreenIf("menu_advanced_screen", []string{"local_access_screen"})
}
