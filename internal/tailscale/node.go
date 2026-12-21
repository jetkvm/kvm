package tailscale

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/tailscale/wireguard-go/tun"
	"tailscale.com/client/local"
	"tailscale.com/envknob"
	"tailscale.com/ipn"
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/net/tsaddr"
	"tailscale.com/tsnet"
)

const wireGuardPort = 41641

var (
	logoutTimeout      = 10 * time.Second
	statusPollInterval = 15 * time.Second
	prefsTimeout       = 10 * time.Second
)

type Link struct {
	Device        tun.Device
	KernelWG      *KernelWGLink
	SetAddrs      func(addrs []netip.Addr) error
	SetForwarding func(on bool) error
}

type NodeOptions struct {
	StateDir   string
	Hostname   string
	ControlURL string
	AuthKey    string
	ExitNode   bool
	OpenLink   func() (*Link, error)
	Logf       func(format string, args ...any)
	Errorf     func(format string, args ...any)
	Debugf     func(format string, args ...any)
	OnChange   func(status *Status)
}

type Node struct {
	opts    NodeOptions
	closeFn func() error
	lc      *local.Client
	link    *Link
	cancel  context.CancelFunc
	done    chan struct{}

	exitNodeMu sync.Mutex
	forwarding bool

	refreshMu   sync.Mutex
	mu          sync.Mutex
	status      *Status
	addrs       []netip.Addr
	exitNode    bool
	exitNodeErr error
}

func StartNode(opts NodeOptions) (*Node, error) {
	envknob.SetNoLogsNoSupport()

	var link *Link
	if opts.OpenLink != nil {
		var err error
		link, err = opts.OpenLink()
		if err != nil {
			return nil, fmt.Errorf("failed to open the tunnel interface: %w", err)
		}
	}

	var (
		lc      *local.Client
		closeFn func() error
		err     error
	)
	if link != nil && link.KernelWG != nil {
		lc, closeFn, err = startKernelNode(opts, link.KernelWG)
		if err != nil {
			_ = link.KernelWG.close()
			return nil, err
		}
	} else {
		srv := &tsnet.Server{
			Dir:        opts.StateDir,
			Hostname:   opts.Hostname,
			ControlURL: opts.ControlURL,
			AuthKey:    opts.AuthKey,
			Port:       wireGuardPort,
			UserLogf:   opts.Logf,
			Logf:       opts.Debugf,
		}
		if link != nil {
			srv.Tun = link.Device
		}
		if err := srv.Start(); err != nil {
			_ = srv.Close()
			if link != nil && link.Device != nil {
				_ = link.Device.Close()
			}
			return nil, err
		}
		lc, err = srv.LocalClient()
		if err != nil {
			_ = srv.Close()
			return nil, err
		}
		closeFn = srv.Close
	}

	ctx, cancel := context.WithCancel(context.Background())
	n := &Node{
		opts:    opts,
		closeFn: closeFn,
		lc:      lc,
		link:    link,
		cancel:  cancel,
		done:    make(chan struct{}),
		status: &Status{
			Installed:  true,
			Builtin:    true,
			Enabled:    true,
			ControlURL: EffectiveControlURL(opts.ControlURL),
		},
	}
	if opts.ExitNode {
		if err := n.setExitNode(true); err != nil {
			opts.Logf("failed to turn the exit node on: %v", err)
			n.exitNodeErr = err
		}
	}
	n.refresh(ctx)
	go n.watch(ctx)

	return n, nil
}

func (n *Node) SetExitNode(on bool) error {
	err := n.setExitNode(on)
	ctx, cancel := context.WithTimeout(context.Background(), prefsTimeout)
	defer cancel()
	n.refresh(ctx)
	return err
}

func (n *Node) setExitNode(on bool) error {
	n.exitNodeMu.Lock()
	defer n.exitNodeMu.Unlock()

	err := n.applyExitNode(on)
	n.mu.Lock()
	n.exitNode = on && err == nil
	n.exitNodeErr = nil
	n.mu.Unlock()
	return err
}

func (n *Node) applyExitNode(on bool) error {
	if n.link == nil {
		return errors.New("the exit node needs the tunnel interface")
	}
	if on {
		if err := n.link.SetForwarding(true); err != nil {
			return errors.Join(err, n.link.SetForwarding(false))
		}
		n.forwarding = true
	}

	ctx, cancel := context.WithTimeout(context.Background(), prefsTimeout)
	defer cancel()
	prefs := &ipn.MaskedPrefs{AdvertiseRoutesSet: true}
	if on {
		prefs.AdvertiseRoutes = tsaddr.ExitRoutes()
	}
	_, err := n.lc.EditPrefs(ctx, prefs)

	if n.forwarding && (!on || err != nil) {
		err = errors.Join(err, n.link.SetForwarding(false))
		n.forwarding = false
	}
	return err
}

func (n *Node) Status() *Status {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.status
}

func (n *Node) Certificate(ctx context.Context, domain string) (*tls.Certificate, error) {
	certPEM, keyPEM, err := n.lc.CertPair(ctx, domain)
	if err != nil {
		return nil, err
	}
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, err
	}
	return &cert, nil
}

func CertificateRetryAfter(err error) (time.Duration, bool) {
	return local.RateLimitRetryAfter(err)
}

func (n *Node) Close() error {
	n.cancel()
	err := n.closeFn()
	<-n.done

	n.exitNodeMu.Lock()
	defer n.exitNodeMu.Unlock()
	if n.forwarding {
		err = errors.Join(err, n.link.SetForwarding(false))
		n.forwarding = false
	}
	return err
}

func (n *Node) Logout() error {
	ctx, cancel := context.WithTimeout(context.Background(), logoutTimeout)
	defer cancel()
	logoutErr := n.lc.Logout(ctx)
	closeErr := n.Close()
	if logoutErr == nil {
		return closeErr
	}
	return errors.Join(closeErr, os.RemoveAll(n.opts.StateDir))
}

func HasStoredState(stateDir string) bool {
	// Opening a Tailscale store can create it. Read the file without writing
	// and ignore the empty store created before the first login.
	data, err := os.ReadFile(filepath.Join(stateDir, "tailscaled.state"))
	if err != nil {
		return false
	}
	var state map[ipn.StateKey][]byte
	if json.Unmarshal(data, &state) != nil {
		return false
	}
	current := ipn.StateKey(state[ipn.CurrentProfileStateKey])
	var prefs ipn.Prefs
	if current == "" || json.Unmarshal(state[current], &prefs) != nil {
		return false
	}
	return !prefs.LoggedOut && prefs.Persist != nil && prefs.Persist.NodeID != ""
}

func LogoutStored(opts NodeOptions) error {
	if _, err := os.Stat(filepath.Join(opts.StateDir, "tailscaled.state")); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	opts.AuthKey = ""
	opts.OpenLink = nil
	opts.OnChange = nil
	node, err := StartNode(opts)
	if err != nil {
		return err
	}
	node.waitForLoginAttempt(logoutTimeout)
	return node.Logout()
}

func (n *Node) waitForLoginAttempt(timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if status := n.Status(); status.Running || status.AuthURL != "" {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (n *Node) watch(ctx context.Context) {
	defer close(n.done)
	polled := make(chan struct{})
	go n.poll(ctx, polled)
	defer func() { <-polled }()

	for ctx.Err() == nil {
		watcher, err := n.lc.WatchIPNBus(ctx, ipn.NotifyInitialState)
		if err != nil {
			select {
			case <-ctx.Done():
			case <-time.After(time.Second):
			}
			continue
		}

		for {
			if _, err := watcher.Next(); err != nil {
				break
			}
			n.refresh(ctx)
		}
		_ = watcher.Close()
	}
}

func (n *Node) poll(ctx context.Context, done chan<- struct{}) {
	defer close(done)
	ticker := time.NewTicker(statusPollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			n.refresh(ctx)
		}
	}
}

func (n *Node) refresh(ctx context.Context) {
	n.refreshMu.Lock()
	defer n.refreshMu.Unlock()
	st, err := n.lc.StatusWithoutPeers(ctx)
	if err != nil {
		if ctx.Err() == nil {
			n.opts.Logf("failed to read the status: %v", err)
		}
		return
	}
	status := statusFromIPN(st, n.opts.ControlURL)

	n.mu.Lock()
	if n.link != nil {
		status.ExitNode = &ExitNode{
			Enabled:  n.exitNode,
			Approved: n.exitNode && st.Self != nil && st.Self.ExitNodeOption,
		}
		if n.exitNodeErr != nil {
			status.ExitNode.Error = n.exitNodeErr.Error()
		}
	}
	changed := !reflect.DeepEqual(n.status, status)
	n.status = status
	addrsChanged := !slices.Equal(n.addrs, st.TailscaleIPs)
	n.addrs = st.TailscaleIPs
	n.mu.Unlock()

	if addrsChanged && n.link != nil {
		if err := n.link.SetAddrs(st.TailscaleIPs); err != nil {
			n.opts.Logf("failed to configure the tunnel interface: %v", err)
		}
	}
	if changed && n.opts.OnChange != nil {
		n.opts.OnChange(status)
	}
}

func statusFromIPN(st *ipnstate.Status, controlURL string) *Status {
	status := &Status{
		Installed:    true,
		Builtin:      true,
		Enabled:      true,
		Running:      st.BackendState == ipn.Running.String(),
		BackendState: st.BackendState,
		AuthURL:      st.AuthURL,
		ControlURL:   EffectiveControlURL(controlURL),
		Health:       st.Health,
		CertDomains:  st.CertDomains,
	}
	if st.CurrentTailnet != nil {
		status.Tailnet = st.CurrentTailnet.Name
	}
	if st.Self != nil {
		ips := make([]string, len(st.TailscaleIPs))
		for i, ip := range st.TailscaleIPs {
			ips[i] = ip.String()
		}
		status.Self = &Peer{
			HostName:     st.Self.HostName,
			DNSName:      st.Self.DNSName,
			TailscaleIPs: ips,
			Online:       st.Self.Online,
			OS:           st.Self.OS,
		}
	}
	return status
}
