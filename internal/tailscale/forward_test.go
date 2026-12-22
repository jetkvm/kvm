package tailscale

import (
	"io"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/google/nftables"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/vishvananda/netlink"
	"github.com/vishvananda/netns"
	"golang.org/x/sys/unix"
)

const (
	forwardTestEnv = "JETKVM_EXIT_NODE_TEST_NAMESPACE"

	forwardTun = "tun0"
	forwardWan = "wan0"
)

type forwardFamily struct {
	name         string
	bits         int
	routerOnTun  string
	tailnetPeer  string
	routerOnWan  string
	wanGateway   string
	lanHost      string
	internetHost string
	internetBits int
}

var forwardFamilies = []forwardFamily{
	{
		name:         "IPv4",
		bits:         24,
		routerOnTun:  "100.64.0.1",
		tailnetPeer:  "100.64.0.2",
		routerOnWan:  "203.0.113.1",
		wanGateway:   "203.0.113.2",
		lanHost:      "192.168.50.2",
		internetHost: "198.51.100.2",
		internetBits: 32,
	},
	{
		name:         "IPv6",
		bits:         64,
		routerOnTun:  "fd7a:115c:a1e0::1",
		tailnetPeer:  "fd7a:115c:a1e0::2",
		routerOnWan:  "2001:db8::1",
		wanGateway:   "2001:db8::2",
		lanHost:      "fd00:50::2",
		internetHost: "2001:db8:1::2",
		internetBits: 128,
	},
}

func TestForwardingServesOnlyTheTunnel(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root for a private network namespace: sudo go test ./internal/tailscale/ -run TestForwarding")
	}
	if os.Getenv(forwardTestEnv) == "" {
		cmd := exec.Command("/proc/self/exe", "-test.run=^TestForwardingServesOnlyTheTunnel$", "-test.v")
		cmd.Env = append(os.Environ(), forwardTestEnv+"=1")
		cmd.SysProcAttr = &syscall.SysProcAttr{Unshareflags: syscall.CLONE_NEWNET}
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
		return
	}

	tailnet := forwardNamespace(t, forwardTun, func(f forwardFamily) (string, string, string) {
		return f.routerOnTun, f.tailnetPeer, f.routerOnTun
	})
	internet := forwardNamespace(t, forwardWan, func(f forwardFamily) (string, string, string) {
		return f.routerOnWan, f.wanGateway, f.routerOnWan
	})
	// Attach both a routed public internet address and a private RFC1918/ULA
	// address behind wan0's gateway so we can verify public internet passes
	// while both directly-connected LAN and private LAN ranges are blocked.
	wanLink, err := netlink.LinkByName(forwardWan)
	require.NoError(t, err)
	internetHandle, err := netlink.NewHandleAt(internet)
	require.NoError(t, err)
	t.Cleanup(internetHandle.Close)
	internetLo, err := internetHandle.LinkByName("lo")
	require.NoError(t, err)
	for _, f := range forwardFamilies {
		require.NoError(t, internetHandle.AddrAdd(internetLo, forwardAddr(f.internetHost, f.internetBits)))
		require.NoError(t, internetHandle.AddrAdd(internetLo, forwardAddr(f.lanHost, f.internetBits)))
		require.NoError(t, netlink.RouteAdd(&netlink.Route{
			LinkIndex: wanLink.Attrs().Index,
			Dst:       forwardAddr(f.internetHost, f.internetBits).IPNet,
			Gw:        net.ParseIP(f.wanGateway),
		}))
		require.NoError(t, netlink.RouteAdd(&netlink.Route{
			LinkIndex: wanLink.Attrs().Index,
			Dst:       forwardAddr(f.lanHost, f.internetBits).IPNet,
			Gw:        net.ParseIP(f.wanGateway),
		}))
	}
	tailnetPort := forwardEcho(t, tailnet)
	internetPort := forwardEcho(t, internet)

	require.NoError(t, setForwarding(forwardTun, true))
	for _, f := range forwardFamilies {
		seen, err := forwardDial(tailnet, f.internetHost, internetPort)
		require.NoError(t, err, "%s: the tailnet peer must reach the internet", f.name)
		assert.Equal(t, f.routerOnWan, seen, "%s: the internet must see the address of the exit node", f.name)

		_, err = forwardDial(tailnet, f.wanGateway, internetPort)
		assert.Error(t, err, "%s: the tailnet peer must not reach hosts on the exit node's local subnet", f.name)

		_, err = forwardDial(tailnet, f.lanHost, internetPort)
		assert.Error(t, err, "%s: the tailnet peer must not reach private LAN ranges", f.name)

		_, err = forwardDial(internet, f.tailnetPeer, tailnetPort)
		assert.Error(t, err, "%s: the internet must not open a connection to the tailnet", f.name)
	}

	require.NoError(t, removeForwardRules())
	for _, f := range forwardFamilies {
		seen, err := forwardDial(tailnet, f.internetHost, internetPort)
		require.NoError(t, err, "%s: without the rules the bench must route", f.name)
		assert.Equal(t, f.tailnetPeer, seen, "%s: without the rules the peer address must show", f.name)

		_, err = forwardDial(internet, f.tailnetPeer, tailnetPort)
		assert.NoError(t, err, "%s: without the rules the bench must route to the tailnet", f.name)
	}

	require.NoError(t, setForwarding(forwardTun, true))
	require.NoError(t, setForwarding(forwardTun, false))
	for _, path := range forwardSysctls {
		value, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Equal(t, "0", strings.TrimSpace(string(value)), path)
	}
	conn, err := nftables.New()
	require.NoError(t, err)
	tables, err := conn.ListTables()
	require.NoError(t, err)
	for _, table := range tables {
		assert.NotEqual(t, forwardTable, table.Name)
	}
	require.NoError(t, setForwarding(forwardTun, false), "turning it off twice must not fail")
}

func forwardNamespace(t *testing.T, name string, addrs func(forwardFamily) (router, peer, gateway string)) netns.NsHandle {
	t.Helper()
	runtime.LockOSThread()
	own, err := netns.Get()
	require.NoError(t, err)
	ns, err := netns.New()
	require.NoError(t, err)
	require.NoError(t, netns.Set(own))
	runtime.UnlockOSThread()
	require.NoError(t, own.Close())

	peerName := name + "peer"
	require.NoError(t, netlink.LinkAdd(&netlink.Veth{LinkAttrs: netlink.LinkAttrs{Name: name}, PeerName: peerName}))
	routerLink, err := netlink.LinkByName(name)
	require.NoError(t, err)
	peerLink, err := netlink.LinkByName(peerName)
	require.NoError(t, err)
	require.NoError(t, netlink.LinkSetNsFd(peerLink, int(ns)))
	inside, err := netlink.NewHandleAt(ns)
	require.NoError(t, err)
	t.Cleanup(inside.Close)
	peerLink, err = inside.LinkByName(peerName)
	require.NoError(t, err)
	lo, err := inside.LinkByName("lo")
	require.NoError(t, err)
	require.NoError(t, inside.LinkSetUp(lo))

	for _, f := range forwardFamilies {
		router, peer, _ := addrs(f)
		require.NoError(t, netlink.AddrAdd(routerLink, forwardAddr(router, f.bits)))
		require.NoError(t, inside.AddrAdd(peerLink, forwardAddr(peer, f.bits)))
	}
	require.NoError(t, netlink.LinkSetUp(routerLink))
	require.NoError(t, inside.LinkSetUp(peerLink))
	for _, f := range forwardFamilies {
		_, _, gateway := addrs(f)
		require.NoError(t, inside.RouteAdd(&netlink.Route{LinkIndex: peerLink.Attrs().Index, Gw: net.ParseIP(gateway)}))
	}
	return ns
}

func forwardAddr(ip string, bits int) *netlink.Addr {
	parsed := net.ParseIP(ip)
	size := 128
	if parsed.To4() != nil {
		size = 32
	}
	return &netlink.Addr{
		IPNet: &net.IPNet{IP: parsed, Mask: net.CIDRMask(bits, size)},
		Flags: unix.IFA_F_NODAD,
	}
}

func forwardEcho(t *testing.T, ns netns.NsHandle) int {
	t.Helper()
	listeners := make(chan net.Listener, 1)
	go func() {
		runtime.LockOSThread()
		if err := netns.Set(ns); err != nil {
			listeners <- nil
			return
		}
		listener, _ := net.Listen("tcp", ":0")
		listeners <- listener
	}()
	listener := <-listeners
	require.NotNil(t, listener)
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			host, _, _ := net.SplitHostPort(conn.RemoteAddr().String())
			_, _ = io.WriteString(conn, host)
			conn.Close()
		}
	}()
	return listener.Addr().(*net.TCPAddr).Port
}

func forwardEchoLocal(t *testing.T) int {
	t.Helper()
	ipv4, err := net.Listen("tcp4", ":0")
	require.NoError(t, err)
	port := ipv4.Addr().(*net.TCPAddr).Port
	ipv6, err := net.Listen("tcp6", net.JoinHostPort("", strconv.Itoa(port)))
	require.NoError(t, err)
	for _, listener := range []net.Listener{ipv4, ipv6} {
		t.Cleanup(func() { listener.Close() })
		go func() {
			for {
				conn, err := listener.Accept()
				if err != nil {
					return
				}
				host, _, _ := net.SplitHostPort(conn.RemoteAddr().String())
				_, _ = io.WriteString(conn, host)
				conn.Close()
			}
		}()
	}
	return port
}

func forwardDial(ns netns.NsHandle, destination string, port int) (string, error) {
	type result struct {
		seen string
		err  error
	}
	done := make(chan result, 1)
	go func() {
		runtime.LockOSThread()
		if err := netns.Set(ns); err != nil {
			done <- result{err: err}
			return
		}
		conn, err := net.DialTimeout("tcp", net.JoinHostPort(destination, strconv.Itoa(port)), time.Second)
		if err != nil {
			done <- result{err: err}
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
		seen, err := io.ReadAll(conn)
		done <- result{seen: string(seen), err: err}
	}()
	r := <-done
	return r.seen, r.err
}
