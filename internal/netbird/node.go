package netbird

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sync"
	"time"

	"github.com/netbirdio/netbird/client/embed"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	startTimeout          = 30 * time.Second
	stopTimeout           = 10 * time.Second
	retryInterval         = 10 * time.Second
	connectedPollInterval = 30 * time.Second
	connectPollInterval   = 2 * time.Second
)

var kernelModules = []string{
	"wireguard",
	"nf_tables",
	"nft_ct",
	"nft_counter",
	"nft_nat",
	"nft_masq",
	"nft_chain_nat",
	"nft_fib_ipv4",
	"nft_fib_ipv6",
}

var errLoginRequired = errors.New("login required")

type Options struct {
	StateDir      string
	Hostname      string
	ManagementURL string
	LogOutput     io.Writer
	Logf          func(format string, args ...any)
	OnChange      func(status Status)
}

type Node struct {
	opts   Options
	cancel context.CancelFunc
	done   chan struct{}

	mu     sync.Mutex
	status Status
}

func StartNode(opts Options, login *BrowserLogin) *Node {
	ctx, cancel := context.WithCancel(context.Background())
	n := &Node{
		opts:   opts,
		cancel: cancel,
		done:   make(chan struct{}),
		status: Status{
			HasStoredState: HasStoredState(opts.StateDir),
			Enabled:        true,
			State:          StateConnecting,
			ManagementURL:  EffectiveManagementURL(opts.ManagementURL),
		},
	}
	if login != nil {
		n.status.State = StateNeedsLogin
		n.status.LoginURL = login.url()
		// Even a prefilled link can ask the user to confirm the displayed code.
		n.status.LoginCode = login.device.UserCode
	}
	go n.run(ctx, login)
	return n
}

func (n *Node) Status() Status {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.status
}

func (n *Node) Close() {
	n.cancel()
	<-n.done
}

func (n *Node) run(ctx context.Context, login *BrowserLogin) {
	defer close(n.done)

	if login != nil {
		if err := n.finishLogin(ctx, login); err != nil {
			n.update(ctx, Status{State: StateNeedsLogin, Error: err.Error()})
			return
		}
	}

	for ctx.Err() == nil {
		err := n.connect(ctx)
		if errors.Is(err, errLoginRequired) {
			n.update(ctx, Status{State: StateNeedsLogin})
			return
		}
		if err != nil && ctx.Err() == nil {
			n.update(ctx, Status{State: StateConnecting, Error: err.Error()})
		}
		select {
		case <-ctx.Done():
		case <-time.After(retryInterval):
		}
	}
}

func (n *Node) finishLogin(ctx context.Context, login *BrowserLogin) error {
	token, err := login.wait(ctx)
	if err != nil {
		return err
	}
	n.update(ctx, Status{State: StateConnecting})
	return register(ctx, n.opts, embed.Options{JWTToken: token})
}

func (n *Node) connect(ctx context.Context) error {
	key, err := storedPrivateKey(n.opts.StateDir)
	if err != nil {
		return err
	}
	if key == "" {
		return errLoginRequired
	}
	client, err := startClient(ctx, n.opts, embed.Options{PrivateKey: key})
	if err != nil {
		return err
	}
	defer func() {
		if err := stopClient(client); err != nil {
			n.opts.Logf("failed to stop: %v", err)
		}
	}()

	startedAt := time.Now()
	for {
		full, err := client.Status()
		if err != nil {
			return err
		}
		if loginRefused(full.ManagementState.Error) {
			return errLoginRequired
		}
		next := Status{
			State:   StateConnecting,
			DNSName: full.LocalPeerState.FQDN,
			IPv4:    addressOf(full.LocalPeerState.IP),
			IPv6:    addressOf(full.LocalPeerState.IPv6),
		}
		pollInterval := connectPollInterval
		if full.ManagementState.Connected && full.SignalState.Connected {
			next.State = StateConnected
			if time.Since(startedAt) > connectedPollInterval {
				pollInterval = connectedPollInterval
			}
		}
		if synced, err := client.GetLatestSyncResponse(); err == nil {
			if endsAt := synced.GetSessionExpiresAt(); endsAt.IsValid() && endsAt.AsTime().Unix() > 0 {
				next.LoginEndsAt = new(endsAt.AsTime())
			}
		}
		n.update(ctx, next)

		select {
		case <-ctx.Done():
			return nil
		case <-time.After(pollInterval):
		}
	}
}

func (n *Node) update(ctx context.Context, next Status) {
	if ctx.Err() != nil {
		return
	}
	next.HasStoredState = HasStoredState(n.opts.StateDir)
	next.Enabled = true
	next.ManagementURL = EffectiveManagementURL(n.opts.ManagementURL)

	n.mu.Lock()
	changed := !reflect.DeepEqual(n.status, next)
	n.status = next
	n.mu.Unlock()

	if changed {
		if next.Error != "" {
			n.opts.Logf("%s: %s", next.State, next.Error)
		}
		n.opts.OnChange(next)
	}
}

func startClient(ctx context.Context, opts Options, credentials embed.Options) (*embed.Client, error) {
	if err := loadKernelModules(); err != nil {
		return nil, err
	}
	if err := prepareConfig(opts.StateDir); err != nil {
		return nil, err
	}
	probeKey, err := wgtypes.GeneratePrivateKey()
	if err != nil {
		return nil, err
	}
	server, err := dialServer(ctx, opts.ManagementURL, probeKey)
	if err != nil {
		return nil, err
	}
	_ = server.Close()

	credentials.DeviceName = opts.Hostname
	credentials.ManagementURL = EffectiveManagementURL(opts.ManagementURL)
	credentials.ConfigPath = configPath(opts.StateDir)
	credentials.StatePath = filepath.Join(opts.StateDir, "state.json")
	credentials.LogOutput = opts.LogOutput
	credentials.NoUserspace = true
	credentials.DisableClientRoutes = true

	if err := os.Setenv("NB_METRICS_PUSH_ENABLED", "false"); err != nil {
		return nil, err
	}
	client, err := embed.New(credentials)
	if err != nil {
		return nil, fmt.Errorf("failed to create the client: %w", err)
	}
	startCtx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()
	if err := client.Start(startCtx); err != nil {
		if credentials.PrivateKey != "" && loginRefused(err) {
			return nil, errLoginRequired
		}
		if refusal, ok := status.FromError(err); ok {
			return nil, errors.New(refusal.Message())
		}
		return nil, err
	}
	return client, nil
}

func stopClient(client *embed.Client) error {
	ctx, cancel := context.WithTimeout(context.Background(), stopTimeout)
	defer cancel()
	return client.Stop(ctx)
}

func loginRefused(err error) bool {
	if err == nil {
		return false
	}
	code := status.Code(err)
	return code == codes.PermissionDenied || code == codes.InvalidArgument
}

func loadKernelModules() error {
	for _, module := range kernelModules {
		if out, err := exec.Command("modprobe", module).CombinedOutput(); err != nil {
			return fmt.Errorf("failed to load the kernel module %s: %w: %s", module, err, out)
		}
	}
	return nil
}

func configPath(stateDir string) string {
	return filepath.Join(stateDir, "config.json")
}

func prepareConfig(stateDir string) error {
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	if key, err := storedPrivateKey(stateDir); err != nil || key != "" {
		return err
	}
	return os.WriteFile(configPath(stateDir), []byte(`{"DisableDNS":true}`), 0o600)
}

func HasStoredState(stateDir string) bool {
	key, err := storedPrivateKey(stateDir)
	return err == nil && key != ""
}

func storedPrivateKey(stateDir string) (string, error) {
	data, err := os.ReadFile(configPath(stateDir))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var stored struct{ PrivateKey string }
	if err := json.Unmarshal(data, &stored); err != nil {
		return "", nil
	}
	return stored.PrivateKey, nil
}

func addressOf(prefix string) string {
	if parsed, err := netip.ParsePrefix(prefix); err == nil {
		return parsed.Addr().String()
	}
	return prefix
}
