package wireguard

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/vishvananda/netlink"
	"github.com/vishvananda/netns"
	"golang.org/x/sys/unix"
	"golang.zx2c4.com/wireguard/wgctrl"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
)

const (
	namespaceEnv = "JETKVM_WIREGUARD_TEST_NAMESPACE"

	deviceV4    = "10.99.0.5"
	deviceV6    = "fd99::5"
	peerV4      = "10.99.0.1"
	peerV6      = "fd99::1"
	peerSecond  = "10.77.0.9"
	peerOutside = "10.55.0.9"
	lanAddress  = "192.168.50.2"
	lanGateway  = "192.168.50.1"
	lanName     = "lan0"
	peerLink    = "wgpeer"

	handshakeFloodGuard = 50 * time.Millisecond
)

func TestMain(m *testing.M) {
	if os.Geteuid() != 0 || os.Getenv(namespaceEnv) != "" {
		os.Exit(m.Run())
	}
	cmd := exec.Command("/proc/self/exe", os.Args[1:]...)
	cmd.Env = append(os.Environ(), namespaceEnv+"=1")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Unshareflags: syscall.CLONE_NEWNET}
	err := cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		os.Exit(exit.ExitCode())
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

type bench struct {
	t         *testing.T
	manager   *Manager
	deviceKey wgtypes.Key
	peerKey   wgtypes.Key
	psk       wgtypes.Key
	peerPort  int
	echoPort  int
	peerNS    netns.NsHandle
	peer      *netlink.Handle
}

func newBench(t *testing.T, deviceListenPort int) *bench {
	t.Helper()
	return newBenchWithPeer(t, deviceListenPort, true)
}

func newBenchWithPeer(t *testing.T, deviceListenPort int, presharedKey bool) *bench {
	t.Helper()
	if os.Getenv(namespaceEnv) == "" {
		t.Skip("needs root for a private network namespace: sudo go test ./internal/wireguard/")
	}

	logger := zerolog.Nop()
	b := &bench{t: t, manager: NewManager(&logger), peerPort: freeUDPPort(t)}
	b.manager.answerGrace = 0
	var err error
	b.deviceKey, err = wgtypes.GeneratePrivateKey()
	require.NoError(t, err)
	b.peerKey, err = wgtypes.GeneratePrivateKey()
	require.NoError(t, err)
	b.psk, err = wgtypes.GenerateKey()
	require.NoError(t, err)

	t.Cleanup(b.cleanUp)

	lo, err := netlink.LinkByName("lo")
	require.NoError(t, err)
	require.NoError(t, netlink.LinkSetUp(lo))

	lan := &netlink.Dummy{LinkAttrs: netlink.LinkAttrs{Name: lanName}}
	require.NoError(t, netlink.LinkAdd(lan))
	require.NoError(t, netlink.AddrAdd(lan, &netlink.Addr{IPNet: ipNet(lanAddress, 24)}))
	require.NoError(t, netlink.LinkSetUp(lan))
	require.NoError(t, netlink.RouteAdd(&netlink.Route{LinkIndex: lan.Attrs().Index, Gw: net.ParseIP(lanGateway)}))

	attrs := netlink.NewLinkAttrs()
	attrs.Name = peerLink
	require.NoError(t, netlink.LinkAdd(&netlink.Wireguard{LinkAttrs: attrs}))
	link, err := netlink.LinkByName(peerLink)
	require.NoError(t, err)

	device := wgtypes.PeerConfig{
		PublicKey:  b.deviceKey.PublicKey(),
		AllowedIPs: []net.IPNet{*ipNet(deviceV4, 32), *ipNet(deviceV6, 128)},
	}
	if presharedKey {
		device.PresharedKey = &b.psk
	}
	if deviceListenPort != 0 {
		device.Endpoint = &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: deviceListenPort}
	}
	client, err := wgctrl.New()
	require.NoError(t, err)
	defer client.Close()
	require.NoError(t, client.ConfigureDevice(peerLink, wgtypes.Config{
		PrivateKey: &b.peerKey,
		ListenPort: &b.peerPort,
		Peers:      []wgtypes.PeerConfig{device},
	}))

	runtime.LockOSThread()
	own, err := netns.Get()
	require.NoError(t, err)
	b.peerNS, err = netns.New()
	require.NoError(t, err)
	require.NoError(t, netns.Set(own))
	runtime.UnlockOSThread()
	require.NoError(t, own.Close())

	require.NoError(t, netlink.LinkSetNsFd(link, int(b.peerNS)))
	b.peer, err = netlink.NewHandleAt(b.peerNS)
	require.NoError(t, err)
	moved, err := b.peer.LinkByName(peerLink)
	require.NoError(t, err)
	for _, addr := range []*net.IPNet{ipNet(peerV4, 24), ipNet(peerSecond, 32), ipNet(peerOutside, 32), ipNet(peerV6, 64)} {
		require.NoError(t, b.peer.AddrAdd(moved, &netlink.Addr{IPNet: addr, Flags: unix.IFA_F_NODAD}))
	}
	require.NoError(t, b.peer.LinkSetUp(moved))

	listener, err := net.Listen("tcp", ":0")
	require.NoError(t, err)
	t.Cleanup(func() { listener.Close() })
	b.echoPort = listener.Addr().(*net.TCPAddr).Port
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			host, _, _ := net.SplitHostPort(conn.RemoteAddr().String())
			_, _ = conn.Write([]byte(host))
			conn.Close()
		}
	}()
	return b
}

func (b *bench) cleanUp() {
	_ = b.manager.Apply(Config{})
	if b.peer != nil {
		b.peer.Close()
	}
	if b.peerNS.IsOpen() {
		b.peerNS.Close()
	}
	for _, name := range []string{InterfaceName, lanName, peerLink} {
		if link, err := netlink.LinkByName(name); err == nil {
			_ = netlink.LinkDel(link)
		}
	}
	for _, family := range []int{netlink.FAMILY_V4, netlink.FAMILY_V6} {
		for _, rule := range tableRules(b.t, family) {
			_ = netlink.RuleDel(&rule)
		}
	}
}

func (b *bench) config() Config {
	cfg := Config{
		Enabled:    true,
		PrivateKey: b.deviceKey.String(),
		Addresses:  []string{deviceV4 + "/24", deviceV6 + "/64"},
		Peers: []Peer{{
			Name:                "bench",
			PublicKey:           b.peerKey.PublicKey().String(),
			PresharedKey:        b.psk.String(),
			Endpoint:            net.JoinHostPort("127.0.0.1", strconv.Itoa(b.peerPort)),
			AllowedIPs:          []string{"10.99.0.0/24", "10.77.0.0/24", "fd99::/64"},
			PersistentKeepalive: 1,
		}},
	}
	require.NoError(b.t, cfg.Validate())
	return cfg
}

func (b *bench) seenFrom(source, destination string) (string, error) {
	type result struct {
		seen string
		err  error
	}
	done := make(chan result, 1)
	go func() {
		runtime.LockOSThread()
		if err := netns.Set(b.peerNS); err != nil {
			done <- result{err: err}
			return
		}
		dialer := net.Dialer{Timeout: 3 * time.Second, LocalAddr: &net.TCPAddr{IP: net.ParseIP(source)}}
		conn, err := dialer.Dial("tcp", net.JoinHostPort(destination, strconv.Itoa(b.echoPort)))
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

func (b *bench) requireReachable(source, destination string) {
	b.t.Helper()
	seen, err := b.seenFrom(source, destination)
	require.NoError(b.t, err)
	require.Equal(b.t, source, seen)
}

func (b *bench) requireReachableWithin(limit time.Duration, source, destination string) {
	b.t.Helper()
	require.Eventually(b.t, func() bool {
		seen, err := b.seenFrom(source, destination)
		return err == nil && seen == source
	}, limit, 100*time.Millisecond)
}

func (b *bench) peerStatus() PeerStatus {
	b.t.Helper()
	status := b.manager.Status()
	require.Len(b.t, status.Peers, 1)
	return status.Peers[0]
}

func ipNet(address string, bits int) *net.IPNet {
	ip := net.ParseIP(address)
	if v4 := ip.To4(); v4 != nil {
		return &net.IPNet{IP: v4, Mask: net.CIDRMask(bits, 32)}
	}
	return &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, 128)}
}

func freeUDPPort(t *testing.T) int {
	t.Helper()
	conn, err := net.ListenUDP("udp", &net.UDPAddr{})
	require.NoError(t, err)
	defer conn.Close()
	return conn.LocalAddr().(*net.UDPAddr).Port
}

func tableRules(t *testing.T, family int) []netlink.Rule {
	t.Helper()
	filter := netlink.NewRule()
	filter.Table = RouteTable
	rules, err := netlink.RuleListFiltered(family, filter, netlink.RT_FILTER_TABLE)
	require.NoError(t, err)
	return rules
}

func ruleSources(t *testing.T) []string {
	t.Helper()
	var sources []string
	for _, family := range []int{netlink.FAMILY_V4, netlink.FAMILY_V6} {
		for _, rule := range tableRules(t, family) {
			sources = append(sources, fmt.Sprintf("%d %s", rule.Priority, rule.Src))
		}
	}
	sort.Strings(sources)
	return sources
}

func routes(t *testing.T, table int) []string {
	t.Helper()
	list, err := netlink.RouteListFiltered(netlink.FAMILY_ALL, &netlink.Route{Table: table}, netlink.RT_FILTER_TABLE)
	require.NoError(t, err)
	var out []string
	for _, route := range list {
		link, err := netlink.LinkByIndex(route.LinkIndex)
		require.NoError(t, err)
		destination := "default"
		if route.Dst != nil {
			destination = route.Dst.String()
		}
		out = append(out, destination+" dev "+link.Attrs().Name)
	}
	sort.Strings(out)
	return out
}

func addresses(t *testing.T, name string) []string {
	t.Helper()
	link, err := netlink.LinkByName(name)
	require.NoError(t, err)
	list, err := netlink.AddrList(link, netlink.FAMILY_ALL)
	require.NoError(t, err)
	var out []string
	for _, address := range list {
		if !address.IP.IsLinkLocalUnicast() {
			out = append(out, address.IPNet.String())
		}
	}
	sort.Strings(out)
	return out
}

func outgoingLink(t *testing.T, destination, source string) string {
	t.Helper()
	options := &netlink.RouteGetOptions{}
	if source != "" {
		options.SrcAddr = net.ParseIP(source)
	}
	found, err := netlink.RouteGetWithOptions(net.ParseIP(destination), options)
	require.NoError(t, err)
	require.Len(t, found, 1)
	link, err := netlink.LinkByIndex(found[0].LinkIndex)
	require.NoError(t, err)
	return link.Attrs().Name
}

func linkExists(name string) bool {
	_, err := netlink.LinkByName(name)
	return err == nil
}

func TestTunnelCarriesTrafficFromTheAllowedRangesOnly(t *testing.T) {
	b := newBench(t, 0)
	require.NoError(t, b.manager.Apply(b.config()))

	b.requireReachable(peerV4, deviceV4)
	b.requireReachable(peerSecond, deviceV4)
	b.requireReachable(peerV6, deviceV6)

	_, err := b.seenFrom(peerOutside, deviceV4)
	require.Error(t, err)

	link, err := netlink.LinkByName(InterfaceName)
	require.NoError(t, err)
	assert.Equal(t, LinkAlias, link.Attrs().Alias)
	assert.Equal(t, 1420, link.Attrs().MTU)
	assert.Equal(t, []string{deviceV4 + "/32", deviceV6 + "/128"}, addresses(t, InterfaceName))

	status := b.manager.Status()
	assert.True(t, status.Up)
	assert.Empty(t, status.Error)
	peer := b.peerStatus()
	assert.Equal(t, "bench", peer.Name)
	require.NotNil(t, peer.SecondsSinceHandshake)
	assert.Less(t, *peer.SecondsSinceHandshake, int64(30))
	assert.Positive(t, peer.RxBytes)
	assert.Positive(t, peer.TxBytes)
	assert.False(t, peer.Unanswered)
	assert.Empty(t, peer.UnresolvedHost)
}

func TestPeerConnectsToTheListenPort(t *testing.T) {
	listenPort := freeUDPPort(t)
	b := newBench(t, listenPort)
	cfg := b.config()
	cfg.ListenPort = listenPort
	cfg.Peers[0].Endpoint = ""
	cfg.Peers[0].PersistentKeepalive = 0
	require.NoError(t, b.manager.Apply(cfg))

	assert.Empty(t, b.peerStatus().Endpoint)
	b.requireReachable(peerV4, deviceV4)

	assert.Equal(t, listenPort, b.manager.Status().ListenPort)
	assert.Equal(t, net.JoinHostPort("127.0.0.1", strconv.Itoa(b.peerPort)), b.peerStatus().Endpoint)
}

func TestOnlyRepliesFromTheTunnelAddressUseTheTunnel(t *testing.T) {
	b := newBench(t, 0)
	mainBefore := routes(t, unix.RT_TABLE_MAIN)
	require.NoError(t, b.manager.Apply(b.config()))

	assert.Equal(t, mainBefore, routes(t, unix.RT_TABLE_MAIN))
	assert.Equal(t, InterfaceName, outgoingLink(t, peerV4, deviceV4))
	assert.Equal(t, lanName, outgoingLink(t, peerV4, lanAddress))
	assert.Equal(t, lanName, outgoingLink(t, peerV4, ""))
}

func TestAllAddressesAsAllowedIPsKeepTheDevicesOwnTrafficOffTheTunnel(t *testing.T) {
	b := newBench(t, 0)
	mainBefore := routes(t, unix.RT_TABLE_MAIN)
	cfg := b.config()
	cfg.Peers[0].AllowedIPs = []string{"0.0.0.0/0", "::/0"}
	require.NoError(t, cfg.Validate())
	require.NoError(t, b.manager.Apply(cfg))

	b.requireReachable(peerV4, deviceV4)
	b.requireReachable(peerOutside, deviceV4)
	b.requireReachable(peerV6, deviceV6)

	assert.Equal(t, mainBefore, routes(t, unix.RT_TABLE_MAIN))
	assert.Equal(t, InterfaceName, outgoingLink(t, "203.0.113.7", deviceV4))
	assert.Equal(t, lanName, outgoingLink(t, "203.0.113.7", lanAddress))
	assert.Equal(t, lanName, outgoingLink(t, "203.0.113.7", ""))
	assert.Equal(t, lanName, outgoingLink(t, peerV4, ""))
}

func TestClientFileOfAServerProductConnectsAndCarriesTraffic(t *testing.T) {
	products := []struct {
		name         string
		presharedKey bool
		file         string
	}{
		{"UniFi", false, `[Interface]
PrivateKey = DEVICE_KEY
Address = 10.99.0.5/32,fd99::5/128
DNS = 10.99.0.1,fd99::1

[Peer]
PublicKey = SERVER_KEY
AllowedIPs = 0.0.0.0/0,::/0
Endpoint = 127.0.0.1:SERVER_PORT
`},
		{"wg-easy", true, `[Interface]
PrivateKey = DEVICE_KEY
Address = 10.99.0.5/24
DNS = 1.1.1.1

[Peer]
PublicKey = SERVER_KEY
PresharedKey = PRESHARED_KEY
AllowedIPs = 0.0.0.0/0, ::/0
PersistentKeepalive = 0
Endpoint = 127.0.0.1:SERVER_PORT
`},
	}
	for _, product := range products {
		t.Run(product.name, func(t *testing.T) {
			b := newBenchWithPeer(t, 0, product.presharedKey)
			text := strings.NewReplacer(
				"DEVICE_KEY", b.deviceKey.String(),
				"SERVER_KEY", b.peerKey.PublicKey().String(),
				"PRESHARED_KEY", b.psk.String(),
				"SERVER_PORT", strconv.Itoa(b.peerPort),
			).Replace(product.file)

			cfg, err := ParseConf(text)
			require.NoError(t, err)
			cfg.Enabled = true
			require.NoError(t, cfg.Validate())
			require.NoError(t, b.manager.Apply(*cfg))

			b.requireReachableWithin(5*time.Second, peerV4, deviceV4)
			b.requireReachable(peerOutside, deviceV4)
			assert.Equal(t, lanName, outgoingLink(t, "203.0.113.7", ""))
		})
	}
}

func TestApplyReplacesAddressesRoutesRulesAndMTU(t *testing.T) {
	b := newBench(t, 0)
	require.NoError(t, b.manager.Apply(b.config()))
	require.Equal(t, []string{"31000 10.99.0.5/32", "31000 fd99::5/128"}, ruleSources(t))
	require.Equal(t,
		[]string{"10.77.0.0/24 dev wg0", "10.99.0.0/24 dev wg0", "fd99::/64 dev wg0"},
		routes(t, RouteTable))

	changed := b.config()
	changed.Addresses = []string{"10.88.0.5/24"}
	changed.Peers[0].AllowedIPs = []string{"10.88.0.0/24"}
	changed.MTU = 1280
	require.NoError(t, changed.Validate())
	require.NoError(t, b.manager.Apply(changed))

	assert.Equal(t, []string{"10.88.0.5/32"}, addresses(t, InterfaceName))
	assert.Equal(t, []string{"31000 10.88.0.5/32"}, ruleSources(t))
	assert.Equal(t, []string{"10.88.0.0/24 dev wg0"}, routes(t, RouteTable))
	link, err := netlink.LinkByName(InterfaceName)
	require.NoError(t, err)
	assert.Equal(t, 1280, link.Attrs().MTU)

	changed.MTU = 0
	require.NoError(t, b.manager.Apply(changed))
	link, err = netlink.LinkByName(InterfaceName)
	require.NoError(t, err)
	assert.Equal(t, 1420, link.Attrs().MTU)
}

func TestTurningOffRemovesOnlyWhatTheManagerAdded(t *testing.T) {
	b := newBench(t, 0)
	lan, err := netlink.LinkByName(lanName)
	require.NoError(t, err)
	foreignRule := netlink.NewRule()
	foreignRule.Priority = 30000
	foreignRule.Table = RouteTable
	foreignRule.Src = ipNet("10.1.2.3", 32)
	require.NoError(t, netlink.RuleAdd(foreignRule))
	require.NoError(t, netlink.RouteAdd(&netlink.Route{
		LinkIndex: lan.Attrs().Index,
		Dst:       ipNet("10.200.0.0", 24),
		Table:     RouteTable,
		Scope:     netlink.SCOPE_LINK,
	}))

	require.NoError(t, b.manager.Apply(b.config()))
	require.Contains(t, ruleSources(t), "31000 10.99.0.5/32")
	require.Contains(t, routes(t, RouteTable), "10.200.0.0/24 dev lan0")

	disabled := b.config()
	disabled.Enabled = false
	require.NoError(t, b.manager.Apply(disabled))

	assert.False(t, linkExists(InterfaceName))
	assert.Equal(t, []string{"30000 10.1.2.3/32"}, ruleSources(t))
	assert.Equal(t, []string{"10.200.0.0/24 dev lan0"}, routes(t, RouteTable))
	status := b.manager.Status()
	assert.False(t, status.Enabled)
	assert.False(t, status.Up)
	assert.Empty(t, status.Peers)
}

func TestHandMadeInterfaceIsLeftAloneUntilWireGuardIsTurnedOn(t *testing.T) {
	b := newBench(t, 0)
	attrs := netlink.NewLinkAttrs()
	attrs.Name = InterfaceName
	require.NoError(t, netlink.LinkAdd(&netlink.Wireguard{LinkAttrs: attrs}))
	handMade, err := netlink.LinkByName(InterfaceName)
	require.NoError(t, err)
	require.NoError(t, netlink.AddrAdd(handMade, &netlink.Addr{IPNet: ipNet("10.55.0.1", 24)}))

	disabled := b.config()
	disabled.Enabled = false
	require.NoError(t, b.manager.Apply(disabled))
	require.Equal(t, []string{"10.55.0.1/24"}, addresses(t, InterfaceName))

	require.NoError(t, b.manager.Apply(b.config()))
	assert.Equal(t, []string{deviceV4 + "/32", deviceV6 + "/128"}, addresses(t, InterfaceName))
	b.requireReachable(peerV4, deviceV4)

	require.NoError(t, b.manager.Apply(disabled))
	assert.False(t, linkExists(InterfaceName))
}

func TestInterfaceOfAnotherTypeNamedWg0IsNotTouched(t *testing.T) {
	b := newBench(t, 0)
	require.NoError(t, netlink.LinkAdd(&netlink.Dummy{LinkAttrs: netlink.LinkAttrs{Name: InterfaceName}}))

	err := b.manager.Apply(b.config())
	require.ErrorContains(t, err, "not a WireGuard interface")
	assert.Equal(t, err.Error(), b.manager.Status().Error)
	assert.Empty(t, ruleSources(t))

	disabled := b.config()
	disabled.Enabled = false
	require.NoError(t, b.manager.Apply(disabled))
	link, err := netlink.LinkByName(InterfaceName)
	require.NoError(t, err)
	assert.Equal(t, "dummy", link.Type())
}

func TestReplaceKeepsTheWorkingTunnelWhenTheNewConfigFails(t *testing.T) {
	b := newBench(t, 0)
	working := b.config()
	require.NoError(t, b.manager.Apply(working))
	b.requireReachable(peerV4, deviceV4)
	time.Sleep(handshakeFloodGuard)

	taken, err := net.ListenUDP("udp", &net.UDPAddr{})
	require.NoError(t, err)
	defer taken.Close()
	broken := b.config()
	broken.ListenPort = taken.LocalAddr().(*net.UDPAddr).Port
	broken.Addresses = []string{"10.88.0.5/24"}

	require.ErrorContains(t, b.manager.Replace(working, broken), "address already in use")

	b.requireReachableWithin(3*time.Second, peerV4, deviceV4)
	status := b.manager.Status()
	assert.Empty(t, status.Error)
	assert.NotEqual(t, broken.ListenPort, status.ListenPort)
	assert.Equal(t, []string{deviceV4 + "/32", deviceV6 + "/128"}, addresses(t, InterfaceName))
}

func TestReplaceLeavesNoInterfaceWhenTheFirstConfigFails(t *testing.T) {
	b := newBench(t, 0)
	taken, err := net.ListenUDP("udp", &net.UDPAddr{})
	require.NoError(t, err)
	defer taken.Close()
	broken := b.config()
	broken.ListenPort = taken.LocalAddr().(*net.UDPAddr).Port

	require.Error(t, b.manager.Replace(Config{}, broken))

	assert.False(t, linkExists(InterfaceName))
	assert.Empty(t, ruleSources(t))
	assert.False(t, b.manager.Status().Enabled)
}

func TestUnresolvedEndpointIsReportedUntilTheNameResolves(t *testing.T) {
	b := newBench(t, 0)
	var resolves atomic.Bool
	b.manager.resolveInterval = 100 * time.Millisecond
	b.manager.lookupIP = func(_ context.Context, host string) ([]net.IP, error) {
		if host != "vpn.test" || !resolves.Load() {
			return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
		}
		return []net.IP{net.ParseIP("127.0.0.1")}, nil
	}
	cfg := b.config()
	cfg.Peers[0].Endpoint = net.JoinHostPort("vpn.test", strconv.Itoa(b.peerPort))
	require.NoError(t, b.manager.Apply(cfg))

	peer := b.peerStatus()
	assert.Equal(t, "vpn.test", peer.UnresolvedHost)
	assert.Empty(t, peer.Endpoint)
	assert.False(t, peer.Unanswered)

	resolves.Store(true)
	require.Eventually(t, func() bool { return b.peerStatus().UnresolvedHost == "" }, 5*time.Second, 50*time.Millisecond)
	b.requireReachableWithin(20*time.Second, peerV4, deviceV4)
}

func TestPeerThatDoesNotAnswerIsReportedAfterTheGraceTime(t *testing.T) {
	b := newBench(t, 0)
	b.manager.answerGrace = 2 * time.Second
	cfg := b.config()
	cfg.Peers[0].Endpoint = net.JoinHostPort("127.0.0.1", strconv.Itoa(freeUDPPort(t)))
	require.NoError(t, b.manager.Apply(cfg))
	applied := time.Now()

	require.Eventually(t, func() bool { return b.peerStatus().TxBytes > 0 }, time.Second, 20*time.Millisecond)
	require.False(t, b.peerStatus().Unanswered)
	require.Less(t, time.Since(applied), 2*time.Second)

	require.Eventually(t, func() bool { return b.peerStatus().Unanswered }, 5*time.Second, 100*time.Millisecond)
	assert.Nil(t, b.peerStatus().SecondsSinceHandshake)
}
