//go:build linux

package tailscale

import (
	"net"
	"net/netip"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"github.com/google/nftables"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/vishvananda/netlink"
	"github.com/vishvananda/netns"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
	"tailscale.com/types/ipproto"
	"tailscale.com/types/views"
	"tailscale.com/wgengine/filter"
	"tailscale.com/wgengine/filter/filtertype"
)

const (
	wgMuxTestEnv     = "JETKVM_WG_MUX_TEST_NAMESPACE"
	tsFilterTestEnv  = "JETKVM_TS_FILTER_TEST_NAMESPACE"
	tsFilterLargeEnv = "JETKVM_TS_FILTER_LARGE_TEST_NAMESPACE"
)

func TestOpenKernelWGFallsBackWhenUserspaceForced(t *testing.T) {
	t.Setenv("JETKVM_TAILSCALE_USERSPACE", "1")
	kwg, err := openKernelWG(t.Logf, "tailscale0")
	assert.Nil(t, kwg)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "JETKVM_TAILSCALE_USERSPACE=1")
}

func TestWGMuxRulesInstallAndRemove(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root for a private network namespace: sudo go test ./internal/tailscale/ -run TestWGMuxRules")
	}
	if os.Getenv(wgMuxTestEnv) == "" {
		cmd := exec.Command("/proc/self/exe", "-test.run=^TestWGMuxRulesInstallAndRemove$", "-test.v")
		cmd.Env = append(os.Environ(), wgMuxTestEnv+"=1")
		cmd.SysProcAttr = &syscall.SysProcAttr{Unshareflags: syscall.CLONE_NEWNET}
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
		return
	}

	require.NoError(t, installWGMuxRules(41641, 41642))

	conn, err := nftables.New()
	require.NoError(t, err)
	tables, err := conn.ListTables()
	require.NoError(t, err)
	var found bool
	for _, tbl := range tables {
		if tbl.Name == wgMuxTable && tbl.Family == nftables.TableFamilyINet {
			found = true
			break
		}
	}
	assert.True(t, found, "expected table inet %s to exist", wgMuxTable)

	require.NoError(t, removeWGMuxRules())
	tables, err = conn.ListTables()
	require.NoError(t, err)
	for _, tbl := range tables {
		assert.NotEqual(t, wgMuxTable, tbl.Name)
	}
	require.NoError(t, removeWGMuxRules(), "removing twice must not fail")
}

func TestKernelTSFilterEnforcesPolicy(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root for a private network namespace: sudo go test ./internal/tailscale/ -run TestKernelTSFilterEnforcesPolicy")
	}
	if os.Getenv(tsFilterTestEnv) == "" {
		cmd := exec.Command("/proc/self/exe", "-test.run=^TestKernelTSFilterEnforcesPolicy$", "-test.v")
		cmd.Env = append(os.Environ(), tsFilterTestEnv+"=1")
		cmd.SysProcAttr = &syscall.SysProcAttr{Unshareflags: syscall.CLONE_NEWNET}
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
		return
	}

	tailnet := forwardNamespace(t, forwardTun, func(f forwardFamily) (string, string, string) {
		return f.routerOnTun, f.tailnetPeer, f.routerOnTun
	})
	forwardNamespace(t, forwardWan, func(f forwardFamily) (string, string, string) {
		return f.routerOnWan, f.wanGateway, f.routerOnWan
	})
	forwardStaticNeighbors(t, tailnet, forwardTun)
	allowedPort := forwardEchoLocal(t)
	blockedPort := forwardEchoLocal(t)

	selfAddrs := []netip.Prefix{
		netip.MustParsePrefix("100.64.0.1/32"),
		netip.MustParsePrefix("fd7a:115c:a1e0::1/128"),
	}
	allPorts := filtertype.PortRange{First: 0, Last: 65535}
	matches := []filter.Match{
		{
			IPProto: views.SliceOf([]ipproto.Proto{ipproto.TCP}),
			Srcs:    []netip.Prefix{netip.MustParsePrefix("100.64.0.2/32")},
			Dsts: []filtertype.NetPortRange{
				{
					Net:   netip.MustParsePrefix("100.64.0.1/32"),
					Ports: filtertype.PortRange{First: uint16(allowedPort), Last: uint16(allowedPort)},
				},
				{Net: netip.MustParsePrefix("203.0.113.0/24"), Ports: allPorts},
			},
		},
	}

	require.NoError(t, installTSFilterRules(forwardTun, false, matches, selfAddrs, nil))

	seen, err := forwardDial(tailnet, "100.64.0.1", allowedPort)
	require.NoError(t, err, "allowed peer and port must pass packet filter")
	assert.Equal(t, "100.64.0.2", seen)

	_, err = forwardDial(tailnet, "100.64.0.1", blockedPort)
	assert.Error(t, err, "a port that the policy does not list must be blocked")

	_, err = forwardDial(tailnet, "203.0.113.1", allowedPort)
	assert.Error(t, err, "permission for an internet range must not open the device's own address in that range")

	allowAll := []filter.Match{
		{
			IPProto: views.SliceOf([]ipproto.Proto{ipproto.TCP, ipproto.UDP, ipproto.ICMPv4, ipproto.ICMPv6}),
			Srcs:    []netip.Prefix{netip.MustParsePrefix("0.0.0.0/0"), netip.MustParsePrefix("::/0")},
			Dsts: []filtertype.NetPortRange{
				{Net: netip.MustParsePrefix("0.0.0.0/0"), Ports: allPorts},
				{Net: netip.MustParsePrefix("::/0"), Ports: allPorts},
			},
		},
	}
	require.NoError(t, installTSFilterRules(forwardTun, false, allowAll, selfAddrs, nil))

	for _, f := range forwardFamilies {
		seen, err := forwardDial(tailnet, f.routerOnTun, blockedPort)
		require.NoError(t, err, "%s: the allow-all policy must open the device's tailnet address", f.name)
		assert.Equal(t, f.tailnetPeer, seen)

		_, err = forwardDial(tailnet, f.routerOnWan, blockedPort)
		assert.Error(t, err, "%s: the allow-all policy must not open the device's other addresses to the tunnel", f.name)
	}

	require.NoError(t, installTSFilterRules(forwardTun, false, matches, selfAddrs, nil))

	// Shields-up mode must block all new inbound connections on tun.
	require.NoError(t, installTSFilterRules(forwardTun, true, matches, selfAddrs, nil))
	_, err = forwardDial(tailnet, "100.64.0.1", allowedPort)
	assert.Error(t, err, "shields-up must block even previously allowed ports")

	require.NoError(t, removeTSFilterRules())
	require.NoError(t, removeTSFilterRules(), "removing twice must not fail")
}

func TestKernelTSFilterHoldsALargeTailnet(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root for a private network namespace: sudo go test ./internal/tailscale/ -run TestKernelTSFilterHoldsALargeTailnet")
	}
	if os.Getenv(tsFilterLargeEnv) == "" {
		cmd := exec.Command("/proc/self/exe", "-test.run=^TestKernelTSFilterHoldsALargeTailnet$", "-test.v")
		cmd.Env = append(os.Environ(), tsFilterLargeEnv+"=1")
		cmd.SysProcAttr = &syscall.SysProcAttr{Unshareflags: syscall.CLONE_NEWNET}
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
		return
	}

	tailnet := forwardNamespace(t, forwardTun, func(f forwardFamily) (string, string, string) {
		return f.routerOnTun, f.tailnetPeer, f.routerOnTun
	})
	forwardStaticNeighbors(t, tailnet, forwardTun)
	port := forwardEchoLocal(t)

	selfAddrs := []netip.Prefix{
		netip.MustParsePrefix("100.64.0.1/32"),
		netip.MustParsePrefix("fd7a:115c:a1e0::1/128"),
	}
	others := make([]netip.Prefix, 0, 20000)
	ipv4 := netip.MustParseAddr("100.100.0.0")
	ipv6 := netip.MustParseAddr("fd7a:115c:a1e0:1::")
	for range 10000 {
		ipv4, ipv6 = ipv4.Next(), ipv6.Next()
		others = append(others, netip.PrefixFrom(ipv4, 32), netip.PrefixFrom(ipv6, 128))
	}
	policy := func(srcs []netip.Prefix) []filter.Match {
		allPorts := filtertype.PortRange{First: 0, Last: 65535}
		return []filter.Match{{
			IPProto: views.SliceOf([]ipproto.Proto{ipproto.TCP, ipproto.UDP, ipproto.ICMPv4, ipproto.ICMPv6}),
			Srcs:    srcs,
			Dsts: []filtertype.NetPortRange{
				{Net: netip.MustParsePrefix("0.0.0.0/0"), Ports: allPorts},
				{Net: netip.MustParsePrefix("::/0"), Ports: allPorts},
			},
		}}
	}

	withPeer := append([]netip.Prefix{}, others...)
	for _, f := range forwardFamilies {
		peer := netip.MustParseAddr(f.tailnetPeer)
		withPeer = append(withPeer, netip.PrefixFrom(peer, peer.BitLen()))
	}
	require.NoError(t, installTSFilterRules(forwardTun, false, policy(withPeer), selfAddrs, nil))
	for _, f := range forwardFamilies {
		seen, err := forwardDial(tailnet, f.routerOnTun, port)
		require.NoError(t, err, "%s: a peer that the policy lists among 20,000 others must connect", f.name)
		assert.Equal(t, f.tailnetPeer, seen)
	}

	require.NoError(t, installTSFilterRules(forwardTun, false, policy(others), selfAddrs, nil))
	for _, f := range forwardFamilies {
		_, err := forwardDial(tailnet, f.routerOnTun, port)
		assert.Error(t, err, "%s: a peer that the policy does not list must not connect", f.name)
	}

	peer4 := netip.MustParseAddr(forwardFamilies[0].tailnetPeer)
	peer6 := netip.MustParseAddr(forwardFamilies[1].tailnetPeer).As16()
	var sameBytes []netip.Prefix
	for _, first := range []netip.Addr{peer4, netip.AddrFrom4([4]byte(peer6[:4]))} {
		var packed [16]byte
		for i := range 4 {
			sameBytes = append(sameBytes, netip.PrefixFrom(first, 32))
			copy(packed[i*4:], first.AsSlice())
			first = first.Next()
		}
		sameBytes = append(sameBytes, netip.PrefixFrom(netip.AddrFrom16(packed), 128))
	}
	require.NoError(t, installTSFilterRules(forwardTun, false, policy(sameBytes), selfAddrs, nil))
	_, err := forwardDial(tailnet, forwardFamilies[0].routerOnTun, port)
	assert.NoError(t, err, "IPv4: the listed peer must connect when an IPv6 source list has the same bytes")
	_, err = forwardDial(tailnet, forwardFamilies[1].routerOnTun, port)
	assert.Error(t, err, "IPv6: an unlisted peer must not connect because its first bytes are a listed IPv4 address")

	require.NoError(t, removeTSFilterRules())
}

func forwardStaticNeighbors(t *testing.T, ns netns.NsHandle, name string) {
	t.Helper()
	routerLink, err := netlink.LinkByName(name)
	require.NoError(t, err)
	inside, err := netlink.NewHandleAt(ns)
	require.NoError(t, err)
	t.Cleanup(inside.Close)
	peerLink, err := inside.LinkByName(name + "peer")
	require.NoError(t, err)
	for _, f := range forwardFamilies {
		require.NoError(t, netlink.NeighSet(&netlink.Neigh{
			LinkIndex:    routerLink.Attrs().Index,
			State:        netlink.NUD_PERMANENT,
			IP:           net.ParseIP(f.tailnetPeer),
			HardwareAddr: peerLink.Attrs().HardwareAddr,
		}))
		require.NoError(t, inside.NeighSet(&netlink.Neigh{
			LinkIndex:    peerLink.Attrs().Index,
			State:        netlink.NUD_PERMANENT,
			IP:           net.ParseIP(f.routerOnTun),
			HardwareAddr: routerLink.Attrs().HardwareAddr,
		}))
	}
}

func TestUpdatePeerPathState(t *testing.T) {
	t0 := time.Now()
	loopback := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 50000}
	ep1 := netip.MustParseAddrPort("192.168.1.50:41641")
	ep2 := netip.MustParseAddrPort("192.168.1.60:41641")

	st := &peerPathState{}

	// 1. Peer on loopback DERP with discovered direct address: seed ep1, but
	// do NOT mark directActive until wireguard.ko proves RX progress on ep1.
	upd := updatePeerPathState(st, wgtypes.Peer{
		Endpoint:          loopback,
		LastHandshakeTime: t0,
		ReceiveBytes:      1000,
	}, ep1)
	require.NotNil(t, upd)
	assert.Equal(t, ep1, upd.AddrPort())
	assert.False(t, st.directActive, "seeded endpoint must not suppress DERP before direct RX proof")

	// 2. If ep1 never receives traffic, directActive remains false so DERP stays usable.
	upd = updatePeerPathState(st, wgtypes.Peer{
		Endpoint:          net.UDPAddrFromAddrPort(ep1),
		LastHandshakeTime: t0,
		ReceiveBytes:      1000,
	}, ep1)
	assert.Nil(t, upd)
	assert.False(t, st.directActive)

	// 3. Once direct RX advances on ep1, directActive becomes true.
	upd = updatePeerPathState(st, wgtypes.Peer{
		Endpoint:          net.UDPAddrFromAddrPort(ep1),
		LastHandshakeTime: t0,
		ReceiveBytes:      5000,
	}, ep1)
	assert.Nil(t, upd)
	assert.True(t, st.directActive)

	// 4. Even if CurAddr is transiently absent, ongoing direct RX keeps directActive true.
	upd = updatePeerPathState(st, wgtypes.Peer{
		Endpoint:          net.UDPAddrFromAddrPort(ep1),
		LastHandshakeTime: t0,
		ReceiveBytes:      9000,
	}, netip.AddrPort{})
	assert.Nil(t, upd)
	assert.True(t, st.directActive)

	// 5. When direct RX stalls and magicsock discovers a new address ep2, migrate
	// to ep2 and clear directActive until ep2 proves itself.
	upd = updatePeerPathState(st, wgtypes.Peer{
		Endpoint:          net.UDPAddrFromAddrPort(ep1),
		LastHandshakeTime: t0,
		ReceiveBytes:      9000,
	}, ep2)
	require.NotNil(t, upd)
	assert.Equal(t, ep2, upd.AddrPort())
	assert.False(t, st.directActive)

	// 6. When direct RX stalls with no CurAddr, directActive clears for DERP failover.
	st.directActive = true
	upd = updatePeerPathState(st, wgtypes.Peer{
		Endpoint:          net.UDPAddrFromAddrPort(ep2),
		LastHandshakeTime: t0,
		ReceiveBytes:      9000,
	}, netip.AddrPort{})
	assert.Nil(t, upd)
	assert.False(t, st.directActive)
}
