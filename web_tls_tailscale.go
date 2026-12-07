package kvm

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jetkvm/kvm/internal/tailscale"
)

const (
	tlsModeTailscale          = "tailscale"
	tailscaleCertFetchTimeout = 3 * time.Minute
	tailscaleCertRenewBefore  = 30 * 24 * time.Hour
	tailscaleCertRenewEvery   = time.Hour
)

type TailscaleCertState struct {
	State      string    `json:"state"`
	Domain     string    `json:"domain"`
	RetryAfter time.Time `json:"retryAfter,omitzero"`
	Error      string    `json:"error,omitempty"`
}

type tailscaleCertificate struct {
	mu       sync.Mutex
	domain   string
	cert     *tls.Certificate
	fetching bool
	asked    time.Time
	state    TailscaleCertState

	fetch    func(ctx context.Context, domain string) (*tls.Certificate, error)
	onChange func()
	now      func() time.Time
	runFetch func(func())
}

var errTailscaleNotRunning = errors.New("tailscale is not running")

var tailscaleCert = &tailscaleCertificate{
	fetch:    fetchTailscaleCertificate,
	now:      time.Now,
	runFetch: func(f func()) { go f() },
}

func init() {
	tailscaleCert.onChange = broadcastTLSState
}

func broadcastTLSState() {
	if session := currentSession; session != nil {
		writeJSONRPCEvent("tlsState", getTLSState(), session)
	}
}

func fetchTailscaleCertificate(ctx context.Context, domain string) (*tls.Certificate, error) {
	tailscaleMu.Lock()
	node := tailscaleNode
	tailscaleMu.Unlock()
	if node == nil {
		return nil, errTailscaleNotRunning
	}
	return node.Certificate(ctx, domain)
}

func tailscaleCertDomain(status *tailscale.Status) string {
	if status == nil || !status.Builtin || !status.Running || len(status.CertDomains) == 0 {
		return ""
	}
	return status.CertDomains[0]
}

func (t *tailscaleCertificate) setDomain(domain string) {
	t.mu.Lock()
	if domain != t.domain {
		t.domain = domain
		t.cert = nil
		t.state = TailscaleCertState{}
	}
	t.mu.Unlock()
	t.ensure(false)
}

func (t *tailscaleCertificate) ensure(retry bool) {
	t.mu.Lock()
	if config.TLSMode != tlsModeTailscale || t.domain == "" || t.fetching {
		t.mu.Unlock()
		return
	}
	failed := t.state.State == "failed"
	renewSoon := t.cert != nil && t.now().Sub(t.asked) < tailscaleCertRenewEvery
	if t.cert != nil && (!t.needsRenewal() || renewSoon) || failed && !retry {
		t.mu.Unlock()
		return
	}
	t.fetching = true
	t.asked = t.now()
	domain := t.domain
	if t.cert == nil {
		t.state = TailscaleCertState{State: "getting", Domain: domain}
	}
	t.mu.Unlock()
	t.onChange()

	t.runFetch(func() { t.fetchFor(domain) })
}

func (t *tailscaleCertificate) needsRenewal() bool {
	return t.cert.Leaf == nil || t.cert.Leaf.NotAfter.Sub(t.now()) < tailscaleCertRenewBefore
}

func (t *tailscaleCertificate) fetchFor(domain string) {
	ctx, cancel := context.WithTimeout(context.Background(), tailscaleCertFetchTimeout)
	defer cancel()
	cert, err := t.fetch(ctx, domain)

	t.mu.Lock()
	t.fetching = false
	if domain != t.domain {
		t.mu.Unlock()
		return
	}
	switch {
	case err == nil:
		t.cert = cert
		t.state = TailscaleCertState{State: "on", Domain: domain}
	case t.cert != nil:
		websecureLogger.Warn().Err(err).Str("domain", domain).Msg("failed to renew the Tailscale certificate")
	default:
		websecureLogger.Warn().Err(err).Str("domain", domain).Msg("failed to get the Tailscale certificate")
		t.state = TailscaleCertState{State: "failed", Domain: domain, Error: err.Error()}
		if after, ok := tailscale.CertificateRetryAfter(err); ok {
			t.state.RetryAfter = t.now().Add(after)
		}
	}
	t.mu.Unlock()
	t.onChange()
}

func (t *tailscaleCertificate) certificateFor(serverName string) *tls.Certificate {
	t.mu.Lock()
	cert := t.cert
	matches := cert != nil && strings.EqualFold(strings.TrimSuffix(serverName, "."), t.domain)
	renew := matches && t.needsRenewal()
	t.mu.Unlock()
	if renew {
		t.ensure(false)
	}
	if !matches {
		return nil
	}
	return cert
}

func (t *tailscaleCertificate) httpsRedirect(r *http.Request) string {
	if r.TLS != nil || config.TLSMode != tlsModeTailscale {
		return ""
	}
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.cert == nil || !strings.EqualFold(strings.TrimSuffix(host, "."), t.domain) {
		return ""
	}
	return "https://" + t.domain + r.URL.RequestURI()
}

func (t *tailscaleCertificate) snapshot() *TailscaleCertState {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.state.State == "" {
		return nil
	}
	state := t.state
	return &state
}
