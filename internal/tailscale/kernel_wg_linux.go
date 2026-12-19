//go:build linux

package tailscale

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/nftables"
	"github.com/google/nftables/binaryutil"
	"github.com/google/nftables/expr"
	"github.com/vishvananda/netlink"
	"go4.org/mem"
	"golang.org/x/sys/unix"
	"golang.zx2c4.com/wireguard/wgctrl"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
	"tailscale.com/client/local"
	"tailscale.com/control/controlclient"
	"tailscale.com/envknob"
	"tailscale.com/ipn"
	"tailscale.com/ipn/ipnauth"
	"tailscale.com/ipn/ipnlocal"
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/ipn/localapi"
	"tailscale.com/ipn/store"
	"tailscale.com/net/dns"
	"tailscale.com/net/memnet"
	"tailscale.com/net/netmon"
	"tailscale.com/net/tsdial"
	"tailscale.com/tailcfg"
	"tailscale.com/tsd"
	"tailscale.com/types/key"
	"tailscale.com/types/logid"
	"tailscale.com/wgengine"
	"tailscale.com/wgengine/filter"
	"tailscale.com/wgengine/magicsock"
	"tailscale.com/wgengine/router"
	"tailscale.com/wgengine/wgcfg"
)

const (
	kernelWGPort   = 41642
	kernelWGMTU    = 1280
	kernelWGTxQLen = 1000
	wgMuxTable     = "jetkvm-wg-mux"

	// Minimum WireGuard packet length: 8-byte UDP header + 32-byte transport header/tag.
	minWireGuardUDPLen = 8 + 32

	// While a peer has received direct UDP traffic within this window, ignore
	// duplicate/stale DERP transport packets so the loopback proxy never
	// hijacks an active direct kernel endpoint.
	directDERPGrace = 15 * time.Second

	// Interval for pushing newly discovered magicsock direct endpoints into
	// kernel WireGuard peers that have not yet established a direct path.
	endpointSyncInterval = 5 * time.Second
)

// KernelWGLink holds a Linux kernel wireguard.ko interface backing tailscale0.
type KernelWGLink struct {
	name       string
	listenPort uint16
	nl         netlink.Link
	wg         *wgctrl.Client
	logf       func(format string, args ...any)
}

func openKernelWG(logf func(format string, args ...any), name string) (*KernelWGLink, error) {
	if os.Getenv("JETKVM_TAILSCALE_USERSPACE") == "1" {
		return nil, errors.New("userspace TUN forced by JETKVM_TAILSCALE_USERSPACE=1")
	}

	for _, mod := range []string{"wireguard", "nf_tables", "nft_ct"} {
		if out, err := exec.Command("modprobe", mod).CombinedOutput(); err != nil {
			return nil, fmt.Errorf("modprobe %s: %w: %s", mod, err, out)
		}
	}

	// Remove any stale interface left behind by a previous crash or TUN run.
	if existing, err := netlink.LinkByName(name); err == nil {
		_ = netlink.LinkDel(existing)
	}

	wgLink := &netlink.Wireguard{
		LinkAttrs: netlink.LinkAttrs{
			Name:   name,
			MTU:    kernelWGMTU,
			TxQLen: kernelWGTxQLen,
		},
	}
	if err := netlink.LinkAdd(wgLink); err != nil {
		return nil, fmt.Errorf("create wireguard link %s: %w", name, err)
	}

	nl, err := netlink.LinkByName(name)
	if err != nil {
		return nil, fmt.Errorf("lookup wireguard link %s: %w", name, err)
	}

	wgc, err := wgctrl.New()
	if err != nil {
		_ = netlink.LinkDel(nl)
		return nil, fmt.Errorf("open wgctrl: %w", err)
	}

	port := kernelWGPort
	if err := wgc.ConfigureDevice(name, wgtypes.Config{ListenPort: &port}); err != nil {
		port = 0
		if err2 := wgc.ConfigureDevice(name, wgtypes.Config{ListenPort: &port}); err2 != nil {
			_ = wgc.Close()
			_ = netlink.LinkDel(nl)
			return nil, fmt.Errorf("configure wireguard listen port: %w", err2)
		}
	}

	dev, err := wgc.Device(name)
	if err != nil {
		_ = wgc.Close()
		_ = netlink.LinkDel(nl)
		return nil, fmt.Errorf("read wireguard device %s: %w", name, err)
	}

	if err := netlink.LinkSetUp(nl); err != nil {
		_ = wgc.Close()
		_ = netlink.LinkDel(nl)
		return nil, fmt.Errorf("bring up %s: %w", name, err)
	}

	configureFQCodeL(nl)
	prioritizeAppThreads(-15)

	return &KernelWGLink{
		name:       name,
		listenPort: uint16(dev.ListenPort),
		nl:         nl,
		wg:         wgc,
		logf:       logf,
	}, nil
}

func (k *KernelWGLink) close() error {
	var errs []error
	errs = append(errs, removeWGMuxRules(), removeTSFilterRules())
	if k.wg != nil {
		errs = append(errs, k.wg.Close())
		k.wg = nil
	}
	if k.nl != nil {
		if err := netlink.LinkDel(k.nl); err != nil && !errors.Is(err, unix.ENODEV) {
			errs = append(errs, err)
		}
		k.nl = nil
	}
	return errors.Join(errs...)
}

// configureFQCodeL applies fq_codel via rtnetlink to tailscale0 and active
// physical interfaces so bulk exit-node bursts do not cause head-of-line
// bufferbloat ahead of WebRTC video and HID packets.
func configureFQCodeL(wgLink netlink.Link) {
	_ = exec.Command("modprobe", "sch_fq_codel").Run()
	_ = os.WriteFile("/proc/sys/net/core/default_qdisc", []byte("fq_codel"), 0o644)

	apply := func(l netlink.Link) {
		qdisc := netlink.NewFqCodel(netlink.QdiscAttrs{
			LinkIndex: l.Attrs().Index,
			Parent:    netlink.HANDLE_ROOT,
		})
		_ = netlink.QdiscReplace(qdisc)
	}
	apply(wgLink)

	links, err := netlink.LinkList()
	if err != nil {
		return
	}
	for _, l := range links {
		attrs := l.Attrs()
		if attrs.Flags&net.FlagLoopback != 0 || attrs.Flags&net.FlagUp == 0 {
			continue
		}
		if l.Type() == "device" {
			apply(l)
		}
	}
}

// prioritizeAppThreads lowers the nice value of this process and its direct
// child processes (such as the native video subprocess) so WebRTC video, HID
// input, and HTTP API threads preempt kernel wireguard workqueues (nice 0) on
// single-core hardware while leaving all idle cycles to kernel WireGuard.
func prioritizeAppThreads(nice int) {
	selfPID := os.Getpid()
	setThreadsNice(selfPID, nice)

	entries, err := os.ReadDir("/proc")
	if err != nil {
		return
	}
	ppidPrefix := "PPid:\t" + strconv.Itoa(selfPID)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid == selfPID {
			continue
		}
		status, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "status"))
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(status), "\n") {
			if strings.TrimSpace(line) == ppidPrefix {
				setThreadsNice(pid, nice)
				break
			}
		}
	}
}

func setThreadsNice(pid, nice int) {
	_ = unix.Setpriority(unix.PRIO_PROCESS, pid, nice)
	tasks, err := os.ReadDir(filepath.Join("/proc", strconv.Itoa(pid), "task"))
	if err != nil {
		return
	}
	for _, t := range tasks {
		if tid, err := strconv.Atoi(t.Name()); err == nil {
			_ = unix.Setpriority(unix.PRIO_PROCESS, tid, nice)
		}
	}
}

// installWGMuxRules installs stateless nftables raw rules that steer WireGuard
// UDP packets (types 1..4) on tsPort to wgPort and rewrite outbound wgPort
// source ports back to tsPort, leaving Disco/STUN packets on tsPort for
// magicsock while bypassing conntrack for outer WireGuard UDP packets.
func installWGMuxRules(tsPort, wgPort uint16) error {
	conn, err := nftables.New()
	if err != nil {
		return err
	}

	table := &nftables.Table{Family: nftables.TableFamilyINet, Name: wgMuxTable}
	conn.AddTable(table)
	conn.DelTable(table)
	conn.AddTable(table)

	accept := nftables.ChainPolicyAccept
	prerouting := conn.AddChain(&nftables.Chain{
		Name:     "prerouting",
		Table:    table,
		Type:     nftables.ChainTypeFilter,
		Hooknum:  nftables.ChainHookPrerouting,
		Priority: nftables.ChainPriorityRaw,
		Policy:   &accept,
	})
	conn.AddRule(&nftables.Rule{
		Table: table,
		Chain: prerouting,
		Exprs: []expr.Any{
			// Leave loopback DERP bridge traffic untouched.
			&expr.Meta{Key: expr.MetaKeyIIFNAME, Register: 1},
			&expr.Cmp{Op: expr.CmpOpNeq, Register: 1, Data: ifname("lo")},
			&expr.Meta{Key: expr.MetaKeyL4PROTO, Register: 1},
			&expr.Cmp{Op: expr.CmpOpEq, Register: 1, Data: []byte{unix.IPPROTO_UDP}},
			// udp dport == tsPort
			&expr.Payload{
				DestRegister: 1,
				Base:         expr.PayloadBaseTransportHeader,
				Offset:       2,
				Len:          2,
			},
			&expr.Cmp{Op: expr.CmpOpEq, Register: 1, Data: binaryutil.BigEndian.PutUint16(tsPort)},
			// udp length >= 40 (8-byte UDP header + 32-byte minimum WireGuard message)
			&expr.Payload{
				DestRegister: 1,
				Base:         expr.PayloadBaseTransportHeader,
				Offset:       4,
				Len:          2,
			},
			&expr.Cmp{Op: expr.CmpOpGte, Register: 1, Data: binaryutil.BigEndian.PutUint16(minWireGuardUDPLen)},
			// WireGuard payload bytes 1..3 must be zero (rules out Disco "TS\xf0\x9f" and STUN).
			&expr.Payload{
				DestRegister: 1,
				Base:         expr.PayloadBaseTransportHeader,
				Offset:       9,
				Len:          3,
			},
			&expr.Cmp{Op: expr.CmpOpEq, Register: 1, Data: []byte{0, 0, 0}},
			// WireGuard payload byte 0 must be in [1..4] (Handshake Init/Resp, Cookie, Data).
			&expr.Payload{
				DestRegister: 1,
				Base:         expr.PayloadBaseTransportHeader,
				Offset:       8,
				Len:          1,
			},
			&expr.Cmp{Op: expr.CmpOpGte, Register: 1, Data: []byte{1}},
			&expr.Cmp{Op: expr.CmpOpLte, Register: 1, Data: []byte{4}},
			// Rewrite udp dport -> wgPort and update UDP checksum incrementally.
			&expr.Immediate{Register: 1, Data: binaryutil.BigEndian.PutUint16(wgPort)},
			&expr.Payload{
				OperationType:  expr.PayloadWrite,
				SourceRegister: 1,
				Base:           expr.PayloadBaseTransportHeader,
				Offset:         2,
				Len:            2,
				CsumType:       expr.CsumTypeInet,
				CsumOffset:     6,
			},
			&expr.Notrack{},
		},
	})

	output := conn.AddChain(&nftables.Chain{
		Name:     "output",
		Table:    table,
		Type:     nftables.ChainTypeFilter,
		Hooknum:  nftables.ChainHookOutput,
		Priority: nftables.ChainPriorityRaw,
		Policy:   &accept,
	})
	conn.AddRule(&nftables.Rule{
		Table: table,
		Chain: output,
		Exprs: []expr.Any{
			// Leave loopback DERP bridge replies untouched.
			&expr.Meta{Key: expr.MetaKeyOIFNAME, Register: 1},
			&expr.Cmp{Op: expr.CmpOpNeq, Register: 1, Data: ifname("lo")},
			&expr.Meta{Key: expr.MetaKeyL4PROTO, Register: 1},
			&expr.Cmp{Op: expr.CmpOpEq, Register: 1, Data: []byte{unix.IPPROTO_UDP}},
			// udp sport == wgPort
			&expr.Payload{
				DestRegister: 1,
				Base:         expr.PayloadBaseTransportHeader,
				Offset:       0,
				Len:          2,
			},
			&expr.Cmp{Op: expr.CmpOpEq, Register: 1, Data: binaryutil.BigEndian.PutUint16(wgPort)},
			// Rewrite udp sport -> tsPort and update UDP checksum incrementally.
			&expr.Immediate{Register: 1, Data: binaryutil.BigEndian.PutUint16(tsPort)},
			&expr.Payload{
				OperationType:  expr.PayloadWrite,
				SourceRegister: 1,
				Base:           expr.PayloadBaseTransportHeader,
				Offset:         0,
				Len:            2,
				CsumType:       expr.CsumTypeInet,
				CsumOffset:     6,
			},
			&expr.Notrack{},
		},
	})

	return conn.Flush()
}

func removeWGMuxRules() error {
	conn, err := nftables.New()
	if err != nil {
		return err
	}
	conn.DelTable(&nftables.Table{Family: nftables.TableFamilyINet, Name: wgMuxTable})
	if err := conn.Flush(); err != nil && !errors.Is(err, unix.ENOENT) {
		return err
	}
	return nil
}

func nodePublicToWGKey(pk key.NodePublic) wgtypes.Key {
	var raw [32]byte
	pk.AppendTo(raw[:0])
	return wgtypes.Key(raw)
}

type derpPeerProxy struct {
	peerKey  key.NodePublic
	conn     *net.UDPConn
	regionID atomic.Int32
}

type directPeerState struct {
	directActive  bool
	lastDirectRx  int64
	lastHandshake time.Time
	lastDirectAt  time.Time
	derpInjected  uint64
	seenDERPCount uint64
}

// kernelWGEngine wraps Tailscale's userspace wgengine (keeping magicsock STUN,
// Disco, and DERP intact) while offloading all WireGuard packet encryption,
// decryption, and routing to Linux kernel wireguard.ko.
type kernelWGEngine struct {
	wgengine.Engine
	kwg       *KernelWGLink
	magicConn *magicsock.Conn
	logf      func(format string, args ...any)

	lb atomic.Pointer[ipnlocal.LocalBackend]

	mu           sync.Mutex
	filterMu     sync.Mutex
	closed       bool
	privateKey   key.NodePrivate
	muxTSPort    uint16
	shieldsUp    bool
	filterGen    uint64
	peerConfigFn func(key.NodePublic) ([]netip.Prefix, bool)
	derpProxies  map[key.NodePublic]*derpPeerProxy
	knownPeers   map[key.NodePublic]bool
	directPeers  map[key.NodePublic]*directPeerState

	filterSyncCh chan struct{}
	stopCh       chan struct{}
	stopOnce     sync.Once
}

func (e *kernelWGEngine) startBackgroundLoops() {
	go e.runFilterSyncLoop()
	go e.runEndpointSyncLoop()
}

func (e *kernelWGEngine) SetPeerConfigFunc(fn func(key.NodePublic) ([]netip.Prefix, bool)) {
	e.mu.Lock()
	e.peerConfigFn = fn
	e.mu.Unlock()
	// Keep the embedded userspace wireguard-go device peerless so it never
	// initiates conflicting handshakes on Tailscale's UDP port.
	e.Engine.SetPeerConfigFunc(func(key.NodePublic) ([]netip.Prefix, bool) {
		return nil, false
	})
}

func (e *kernelWGEngine) SetPeerByIPPacketFunc(func(netip.Addr) (key.NodePublic, bool)) {
	// Keep the embedded userspace wireguard-go device peerless on outbound paths.
	e.Engine.SetPeerByIPPacketFunc(func(netip.Addr) (key.NodePublic, bool) {
		return key.NodePublic{}, false
	})
}

func (e *kernelWGEngine) SetFilter(filt *filter.Filter) {
	e.Engine.SetFilter(filt)
	e.mu.Lock()
	e.shieldsUp = filt == nil || filt.ShieldsUp()
	e.filterGen++
	closed := e.closed
	e.mu.Unlock()
	if !closed {
		select {
		case e.filterSyncCh <- struct{}{}:
		default:
		}
	}
}

func (e *kernelWGEngine) runFilterSyncLoop() {
	for {
		select {
		case <-e.stopCh:
			return
		case <-e.filterSyncCh:
			e.applyPacketFilter()
		}
	}
}

func (e *kernelWGEngine) applyPacketFilter() {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	shieldsUp := e.shieldsUp
	gen := e.filterGen
	e.mu.Unlock()

	var (
		matches   []filter.Match
		selfAddrs []netip.Prefix
		peers     []tailcfg.NodeView
	)
	if !shieldsUp {
		if lb := e.lb.Load(); lb != nil {
			if nm := lb.NetMapWithPeers(); nm != nil {
				matches = nm.PacketFilter
				addrs := nm.GetAddresses()
				selfAddrs = make([]netip.Prefix, addrs.Len())
				for i := range addrs.Len() {
					selfAddrs[i] = addrs.At(i)
				}
				peers = nm.Peers
			} else {
				shieldsUp = true
			}
		} else {
			shieldsUp = true
		}
	}

	e.filterMu.Lock()
	defer e.filterMu.Unlock()

	e.mu.Lock()
	stale := e.closed || e.filterGen != gen
	e.mu.Unlock()
	if stale {
		return
	}

	if err := installTSFilterRules(e.kwg.name, shieldsUp, matches, selfAddrs, peers); err != nil && e.logf != nil {
		e.logf("kernel-wg: failed to apply nftables packet filter: %v", err)
	}
}

func (e *kernelWGEngine) Reconfig(cfg *wgcfg.Config, routerCfg *router.Config, dnsCfg *dns.Config) error {
	err := e.Engine.Reconfig(cfg, routerCfg, dnsCfg)

	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return err
	}

	if tsPort := e.magicConn.LocalPort(); tsPort != 0 && tsPort != e.muxTSPort {
		if muxErr := installWGMuxRules(tsPort, e.kwg.listenPort); muxErr != nil {
			if e.logf != nil {
				e.logf("kernel-wg: failed to install nftables UDP mux (%d <-> %d): %v", tsPort, e.kwg.listenPort, muxErr)
			}
		} else {
			e.muxTSPort = tsPort
			if e.logf != nil {
				e.logf("kernel-wg: installed stateless UDP mux port %d <-> kernel wireguard %s:%d", tsPort, e.kwg.name, e.kwg.listenPort)
			}
		}
	}

	if !e.privateKey.Equal(cfg.PrivateKey) {
		var wgPriv wgtypes.Key
		if !cfg.PrivateKey.IsZero() {
			wgPriv = key.NodePrivateAs[wgtypes.Key](cfg.PrivateKey)
		}
		if cfgErr := e.kwg.wg.ConfigureDevice(e.kwg.name, wgtypes.Config{PrivateKey: &wgPriv}); cfgErr != nil {
			if e.logf != nil {
				e.logf("kernel-wg: failed to set private key: %v", cfgErr)
			}
		} else {
			e.privateKey = cfg.PrivateKey
		}
	}

	return err
}

func (e *kernelWGEngine) SyncDevicePeer(pk key.NodePublic) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return
	}
	e.syncPeerLocked(pk)
}

func (e *kernelWGEngine) ResetDevicePeer(pk key.NodePublic) {
	e.Engine.ResetDevicePeer(pk)

	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return
	}
	e.removePeerLocked(pk)
	e.syncPeerLocked(pk)
}

func (e *kernelWGEngine) UpdateStatus(sb *ipnstate.StatusBuilder) {
	if sb.WantPeers {
		if dev, err := e.kwg.wg.Device(e.kwg.name); err == nil {
			for _, p := range dev.Peers {
				pk := key.NodePublicFromRaw32(mem.B(p.PublicKey[:]))
				sb.AddPeer(pk, &ipnstate.PeerStatus{
					RxBytes:       p.ReceiveBytes,
					TxBytes:       p.TransmitBytes,
					LastHandshake: p.LastHandshakeTime,
					InEngine:      true,
				})
			}
		}
	}
	e.magicConn.UpdateStatus(sb)
}

func (e *kernelWGEngine) syncPeerLocked(pk key.NodePublic) {
	if e.peerConfigFn == nil {
		return
	}
	allowedIPs, ok := e.peerConfigFn(pk)
	if !ok || len(allowedIPs) == 0 {
		e.removePeerLocked(pk)
		return
	}

	wgPub := nodePublicToWGKey(pk)
	ipNets := make([]net.IPNet, 0, len(allowedIPs))
	for _, pfx := range allowedIPs {
		ipNets = append(ipNets, *ipNet(pfx))
	}

	peerCfg := wgtypes.PeerConfig{
		PublicKey:         wgPub,
		ReplaceAllowedIPs: true,
		AllowedIPs:        ipNets,
	}

	if existing := e.lookupKernelPeer(wgPub); existing == nil || existing.Endpoint == nil || existing.Endpoint.IP.IsLoopback() {
		if ep := e.discoverPeerEndpointLocked(pk); ep != nil {
			peerCfg.Endpoint = ep
		}
	}

	if err := e.kwg.wg.ConfigureDevice(e.kwg.name, wgtypes.Config{Peers: []wgtypes.PeerConfig{peerCfg}}); err != nil {
		if e.logf != nil {
			e.logf("kernel-wg: failed to sync peer %s: %v", pk.ShortString(), err)
		}
		return
	}
	e.knownPeers[pk] = true
}

func (e *kernelWGEngine) lookupKernelPeer(wgPub wgtypes.Key) *wgtypes.Peer {
	dev, err := e.kwg.wg.Device(e.kwg.name)
	if err != nil {
		return nil
	}
	for i := range dev.Peers {
		if dev.Peers[i].PublicKey == wgPub {
			return &dev.Peers[i]
		}
	}
	return nil
}

// discoverPeerEndpointLocked returns the best known endpoint for pk so kernel
// WireGuard can initiate outbound handshakes: first magicsock's active direct
// CurAddr, then a peer's netmap UDP endpoint, and finally a per-peer loopback
// DERP proxy when only a home DERP region is known.
func (e *kernelWGEngine) discoverPeerEndpointLocked(pk key.NodePublic) *net.UDPAddr {
	sb := &ipnstate.StatusBuilder{WantPeers: true}
	e.magicConn.UpdateStatus(sb)
	if ps := sb.Status().Peer[pk]; ps != nil && ps.CurAddr != "" {
		if ap, err := netip.ParseAddrPort(ps.CurAddr); err == nil {
			return net.UDPAddrFromAddrPort(ap)
		}
	}

	if lb := e.lb.Load(); lb != nil {
		if nm := lb.NetMapWithPeers(); nm != nil {
			for _, p := range nm.Peers {
				if p.Key() != pk {
					continue
				}
				eps := p.Endpoints()
				for i := range eps.Len() {
					ap := eps.At(i)
					if ap.IsValid() && !ap.Addr().IsLoopback() {
						return net.UDPAddrFromAddrPort(ap)
					}
				}
				if region := p.HomeDERP(); region > 0 {
					if proxy, err := e.ensureDERPProxyLocked(pk, region); err == nil {
						if laddr, ok := proxy.conn.LocalAddr().(*net.UDPAddr); ok {
							return laddr
						}
					}
				}
				break
			}
		}
	}
	return nil
}

func (e *kernelWGEngine) runEndpointSyncLoop() {
	ticker := time.NewTicker(endpointSyncInterval)
	defer ticker.Stop()
	for {
		select {
		case <-e.stopCh:
			return
		case <-ticker.C:
			e.refreshDiscoveredEndpoints()
		}
	}
}

func (e *kernelWGEngine) refreshDiscoveredEndpoints() {
	sb := &ipnstate.StatusBuilder{WantPeers: true}
	e.magicConn.UpdateStatus(sb)
	peerStatuses := sb.Status().Peer

	dev, err := e.kwg.wg.Device(e.kwg.name)
	if err != nil {
		return
	}
	kernelPeers := make(map[wgtypes.Key]wgtypes.Peer, len(dev.Peers))
	for _, p := range dev.Peers {
		kernelPeers[p.PublicKey] = p
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return
	}

	now := time.Now()
	var updates []wgtypes.PeerConfig
	for pk := range e.knownPeers {
		wgPub := nodePublicToWGKey(pk)
		kp, ok := kernelPeers[wgPub]
		if !ok {
			continue
		}

		// Update cached direct-path liveness using the single periodic dump so
		// handleDERPRecv never performs per-packet netlink dumps and never
		// counts DERP-injected packets as direct traffic.
		st := e.directPeers[pk]
		if st == nil {
			st = &directPeerState{}
			e.directPeers[pk] = st
		}
		isDirect := kp.Endpoint != nil && !kp.Endpoint.IP.IsLoopback() && !kp.LastHandshakeTime.IsZero()
		if !isDirect {
			st.directActive = false
			st.lastDirectRx = kp.ReceiveBytes
			st.lastHandshake = kp.LastHandshakeTime
			st.seenDERPCount = st.derpInjected
		} else {
			if st.derpInjected == st.seenDERPCount && (kp.ReceiveBytes > st.lastDirectRx || kp.LastHandshakeTime.After(st.lastHandshake)) {
				st.lastDirectAt = now
			}
			st.lastDirectRx = kp.ReceiveBytes
			st.lastHandshake = kp.LastHandshakeTime
			st.seenDERPCount = st.derpInjected
			st.directActive = !st.lastDirectAt.IsZero() && now.Sub(st.lastDirectAt) < directDERPGrace
		}

		ps := peerStatuses[pk]
		if ps == nil || ps.CurAddr == "" {
			continue
		}
		ap, err := netip.ParseAddrPort(ps.CurAddr)
		if err != nil || ap.Addr().IsLoopback() {
			continue
		}
		// Only seed or upgrade peers that have no endpoint or are currently
		// pinned to the loopback DERP proxy; leave active direct endpoints
		// managed by kernel WireGuard roaming.
		if isDirect && time.Since(kp.LastHandshakeTime) < 3*time.Minute {
			continue
		}
		updates = append(updates, wgtypes.PeerConfig{
			PublicKey:  wgPub,
			UpdateOnly: true,
			Endpoint:   net.UDPAddrFromAddrPort(ap),
		})
	}
	if len(updates) > 0 {
		_ = e.kwg.wg.ConfigureDevice(e.kwg.name, wgtypes.Config{Peers: updates})
	}
}

func (e *kernelWGEngine) removePeerLocked(pk key.NodePublic) {
	if p, ok := e.derpProxies[pk]; ok {
		_ = p.conn.Close()
		delete(e.derpProxies, pk)
	}
	delete(e.directPeers, pk)
	if !e.knownPeers[pk] {
		return
	}
	wgPub := nodePublicToWGKey(pk)
	_ = e.kwg.wg.ConfigureDevice(e.kwg.name, wgtypes.Config{
		Peers: []wgtypes.PeerConfig{{
			PublicKey: wgPub,
			Remove:    true,
		}},
	})
	delete(e.knownPeers, pk)
}

func (e *kernelWGEngine) ensureDERPProxyLocked(src key.NodePublic, regionID int) (*derpPeerProxy, error) {
	if proxy, ok := e.derpProxies[src]; ok {
		proxy.regionID.Store(int32(regionID))
		return proxy, nil
	}
	raddr := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: int(e.kwg.listenPort)}
	conn, err := net.DialUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0}, raddr)
	if err != nil {
		return nil, err
	}
	proxy := &derpPeerProxy{peerKey: src, conn: conn}
	proxy.regionID.Store(int32(regionID))
	e.derpProxies[src] = proxy
	go e.runDERPProxyReadLoop(proxy)
	return proxy, nil
}

// shouldSkipDERPForDirectLocked reports whether src currently has a verified
// direct kernel UDP path (updated periodically by refreshDiscoveredEndpoints)
// that would be hijacked if we injected pkt from the loopback DERP proxy.
// Fresh WireGuard handshake initiations (type 1) and peers whose direct path
// is inactive or stale are always allowed through.
func (e *kernelWGEngine) shouldSkipDERPForDirectLocked(src key.NodePublic, pkt []byte, now time.Time) bool {
	st := e.directPeers[src]
	if len(pkt) > 0 && pkt[0] == 1 {
		if st != nil {
			st.directActive = false
		}
		return false
	}
	if st == nil || !st.directActive {
		return false
	}
	if now.Sub(st.lastDirectAt) >= directDERPGrace {
		st.directActive = false
		return false
	}
	return true
}

// handleDERPRecv bridges DERP-relayed WireGuard packets from magicsock into
// kernel wireguard.ko via a per-peer loopback UDP socket, allowing peers behind
// strict firewalls to establish sessions and seamlessly roam to direct UDP.
func (e *kernelWGEngine) handleDERPRecv(regionID int, src key.NodePublic, pkt []byte) bool {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return true
	}
	if e.shouldSkipDERPForDirectLocked(src, pkt, time.Now()) {
		e.mu.Unlock()
		return true
	}
	proxy, err := e.ensureDERPProxyLocked(src, regionID)
	if err != nil {
		e.mu.Unlock()
		if e.logf != nil {
			e.logf("kernel-wg: failed to open DERP loopback proxy for %s: %v", src.ShortString(), err)
		}
		return true
	}
	st := e.directPeers[src]
	if st == nil {
		st = &directPeerState{}
		e.directPeers[src] = st
	}
	st.directActive = false
	st.derpInjected++
	e.mu.Unlock()

	_, _ = proxy.conn.Write(pkt)
	return true
}

func (e *kernelWGEngine) runDERPProxyReadLoop(proxy *derpPeerProxy) {
	buf := make([]byte, 65536)
	for {
		n, err := proxy.conn.Read(buf)
		if err != nil {
			return
		}
		region := int(proxy.regionID.Load())
		if region == 0 {
			continue
		}
		_, _ = e.magicConn.SendDERPPacketTo(proxy.peerKey, region, buf[:n])
	}
}

func (e *kernelWGEngine) ResetAndStop() (*wgengine.Status, error) {
	e.mu.Lock()
	for pk, p := range e.derpProxies {
		_ = p.conn.Close()
		delete(e.derpProxies, pk)
	}
	e.knownPeers = make(map[key.NodePublic]bool)
	e.directPeers = make(map[key.NodePublic]*directPeerState)
	e.shieldsUp = true
	e.filterGen++
	var zeroKey wgtypes.Key
	_ = e.kwg.wg.ConfigureDevice(e.kwg.name, wgtypes.Config{
		PrivateKey:   &zeroKey,
		ReplacePeers: true,
	})
	e.privateKey = key.NodePrivate{}
	closed := e.closed
	e.mu.Unlock()

	e.filterMu.Lock()
	if !closed {
		_ = installTSFilterRules(e.kwg.name, true, nil, nil, nil)
	}
	e.filterMu.Unlock()
	return e.Engine.ResetAndStop()
}

func (e *kernelWGEngine) Close() {
	e.mu.Lock()
	if !e.closed {
		e.closed = true
		e.filterGen++
		e.stopOnce.Do(func() { close(e.stopCh) })
		for pk, p := range e.derpProxies {
			_ = p.conn.Close()
			delete(e.derpProxies, pk)
		}
		e.knownPeers = nil
		e.directPeers = nil
	}
	e.mu.Unlock()
	_ = removeWGMuxRules()
	e.filterMu.Lock()
	_ = removeTSFilterRules()
	e.filterMu.Unlock()
	e.Engine.Close()
}

func startKernelNode(opts NodeOptions, kwg *KernelWGLink) (*local.Client, func() error, error) {
	envknob.SetNoLogsNoSupport()

	if err := os.MkdirAll(opts.StateDir, 0o700); err != nil {
		return nil, nil, err
	}

	tsLogf := func(format string, args ...any) {
		if opts.Debugf != nil {
			opts.Debugf(format, args...)
		}
	}

	sys := tsd.NewSystem()
	netMon, err := netmon.New(sys.Bus.Get(), tsLogf)
	if err != nil {
		return nil, nil, err
	}
	dialer := &tsdial.Dialer{Logf: tsLogf}
	dialer.SetBus(sys.Bus.Get())

	var kwgEng *kernelWGEngine
	innerEng, err := wgengine.NewUserspaceEngine(tsLogf, wgengine.Config{
		Tun:           nil, // fake no-op TUN; real data plane runs in kernel wireguard.ko
		EventBus:      sys.Bus.Get(),
		ListenPort:    wireGuardPort,
		NetMon:        netMon,
		Dialer:        dialer,
		SetSubsystem:  sys.Set,
		ControlKnobs:  sys.ControlKnobs(),
		HealthTracker: sys.HealthTracker.Get(),
		Metrics:       sys.UserMetricsRegistry(),
		OnDERPRecv: func(regionID int, src key.NodePublic, pkt []byte) bool {
			if kwgEng == nil {
				return false
			}
			return kwgEng.handleDERPRecv(regionID, src, pkt)
		},
	})
	if err != nil {
		_ = netMon.Close()
		return nil, nil, err
	}

	magicConn := sys.MagicSock.Get()
	kwgEng = &kernelWGEngine{
		Engine:       innerEng,
		kwg:          kwg,
		magicConn:    magicConn,
		logf:         opts.Logf,
		shieldsUp:    true,
		derpProxies:  make(map[key.NodePublic]*derpPeerProxy),
		knownPeers:   make(map[key.NodePublic]bool),
		directPeers:  make(map[key.NodePublic]*directPeerState),
		filterSyncCh: make(chan struct{}, 1),
		stopCh:       make(chan struct{}),
	}
	sys.Set(kwgEng)
	sys.HealthTracker.Get().SetMetricsRegistry(sys.UserMetricsRegistry())
	sys.Tun.Get().Start()

	// Fail closed on tailscale0 until LocalBackend loads the tailnet packet filter.
	if err := installTSFilterRules(kwg.name, true, nil, nil, nil); err != nil {
		kwgEng.Close()
		_ = dialer.Close()
		_ = netMon.Close()
		return nil, nil, fmt.Errorf("install initial tailnet packet filter: %w", err)
	}

	if tsPort := magicConn.LocalPort(); tsPort != 0 {
		if err := installWGMuxRules(tsPort, kwg.listenPort); err != nil {
			kwgEng.Close()
			_ = dialer.Close()
			_ = netMon.Close()
			return nil, nil, fmt.Errorf("install wireguard UDP mux: %w", err)
		}
		kwgEng.muxTSPort = tsPort
		if opts.Logf != nil {
			opts.Logf("kernel-wg: active on %s (port %d <-> %d)", kwg.name, tsPort, kwg.listenPort)
		}
	}

	stateFile := filepath.Join(opts.StateDir, "tailscaled.state")
	st, err := store.New(tsLogf, stateFile)
	if err != nil {
		kwgEng.Close()
		_ = dialer.Close()
		_ = netMon.Close()
		return nil, nil, err
	}
	sys.Set(st)

	var lid logid.PublicID
	lb, err := ipnlocal.NewLocalBackend(tsLogf, lid, sys, controlclient.LoginDefault|controlclient.LocalBackendStartKeyOSNeutral)
	if err != nil {
		kwgEng.Close()
		_ = dialer.Close()
		_ = netMon.Close()
		return nil, nil, fmt.Errorf("NewLocalBackend: %w", err)
	}
	kwgEng.lb.Store(lb)
	kwgEng.startBackgroundLoops()
	lb.SetVarRoot(opts.StateDir)

	prefs := ipn.NewPrefs()
	prefs.Hostname = opts.Hostname
	prefs.WantRunning = true
	prefs.ControlURL = opts.ControlURL
	if err := lb.Start(ipn.Options{
		UpdatePrefs: prefs,
		AuthKey:     opts.AuthKey,
	}); err != nil {
		lb.Shutdown()
		_ = dialer.Close()
		_ = netMon.Close()
		return nil, nil, fmt.Errorf("starting backend: %w", err)
	}

	shutdownCtx, shutdownCancel := context.WithCancel(context.Background())
	if lb.State() == ipn.NeedsLogin {
		if err := lb.StartLoginInteractive(shutdownCtx); err != nil {
			shutdownCancel()
			lb.Shutdown()
			_ = dialer.Close()
			_ = netMon.Close()
			return nil, nil, fmt.Errorf("StartLoginInteractive: %w", err)
		}
	}

	lah := localapi.NewHandler(localapi.HandlerConfig{
		Actor:    ipnauth.Self,
		Backend:  lb,
		Logf:     tsLogf,
		LogID:    lid,
		EventBus: sys.Bus.Get(),
	})
	lah.PermitWrite = true
	lah.PermitRead = true

	lal := memnet.Listen("local-tailscaled.sock:80")
	lc := &local.Client{Dial: lal.Dial}
	srv := &http.Server{Handler: lah}
	lb.ConfigureWebClient(lc)
	go func() {
		if err := srv.Serve(lal); err != nil && !errors.Is(err, http.ErrServerClosed) {
			tsLogf("localapi serve error: %v", err)
		}
	}()

	closeFn := func() error {
		shutdownCancel()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
		_ = lal.Close()
		lb.Shutdown()
		_ = dialer.Close()
		_ = netMon.Close()
		return kwg.close()
	}

	return lc, closeFn, nil
}
