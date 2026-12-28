package videosend

import (
	"net"
	"net/netip"
	"sync/atomic"

	"github.com/pion/transport/v3"
	"github.com/pion/transport/v3/stdnet"
)

type route struct {
	conn *net.UDPConn
	addr netip.AddrPort
	pace uint32
}

type routeNet struct {
	*stdnet.Net
	current atomic.Pointer[route]
}

func newRouteNet() (*routeNet, error) {
	n, err := stdnet.NewNet()
	if err != nil {
		return nil, err
	}
	return &routeNet{Net: n}, nil
}

func (n *routeNet) ListenUDP(network string, laddr *net.UDPAddr) (transport.UDPConn, error) {
	conn, err := net.ListenUDP(network, laddr)
	if err != nil {
		return nil, err
	}
	if laddr != nil && laddr.IP.IsMulticast() {
		return conn, nil
	}
	return &routeConn{UDPConn: conn, net: n}, nil
}

func (n *routeNet) ListenPacket(network, address string) (net.PacketConn, error) {
	conn, err := net.ListenPacket(network, address)
	if err != nil {
		return nil, err
	}
	if udp, ok := conn.(*net.UDPConn); ok {
		return &routeConn{UDPConn: udp, net: n}, nil
	}
	return conn, nil
}

type routeConn struct {
	*net.UDPConn
	net *routeNet
}

func (c *routeConn) WriteTo(p []byte, addr net.Addr) (int, error) {
	switch classify(p) {
	case packetMedia:
		if udpAddr, ok := addr.(*net.UDPAddr); ok {
			c.net.use(c.UDPConn, udpAddr.AddrPort())
		}
	case packetRelayed:
		c.net.current.Store(nil)
	}
	return c.UDPConn.WriteTo(p, addr)
}

func (n *routeNet) use(conn *net.UDPConn, addr netip.AddrPort) {
	if r := n.current.Load(); r != nil && r.conn == conn && r.addr == addr {
		return
	}
	r := &route{conn: conn, addr: addr}
	if !onLink(addr.Addr()) {
		r.pace = remotePacketIntervalUs
	}
	n.current.Store(r)
}

const remotePacketIntervalUs = 500

type packetKind int

const (
	packetOther packetKind = iota
	packetMedia
	packetRelayed
)

const stunSendIndication = 0x0016

func classify(p []byte) packetKind {
	if len(p) < 2 {
		return packetOther
	}
	switch b := p[0]; {
	case b >= 20 && b <= 63, b >= 128 && b <= 191:
		return packetMedia
	case b >= 64 && b <= 79, uint16(b)<<8|uint16(p[1]) == stunSendIndication:
		return packetRelayed
	}
	return packetOther
}

func onLink(addr netip.Addr) bool {
	addr = addr.Unmap()
	if addr.IsLoopback() || addr.IsLinkLocalUnicast() {
		return true
	}
	interfaces, err := net.Interfaces()
	if err != nil {
		return false
	}
	for _, iface := range interfaces {
		if len(iface.HardwareAddr) == 0 || iface.Flags&net.FlagBroadcast == 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if ipNet, ok := a.(*net.IPNet); ok && ipNet.Contains(addr.WithZone("").AsSlice()) {
				return true
			}
		}
	}
	return false
}
