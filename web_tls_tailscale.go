package kvm

import (
	"cmp"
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
	tailscaleCertRetryFirst   = 5 * time.Second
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
	failures int
	retryAt  time.Time
	state    TailscaleCertState

	fetch    func(ctx context.Context, domain string) (*tls.Certificate, error)
	now      func() time.Time
	runFetch func(func())
	after    func(time.Duration, func())
}

var errTailscaleNotRunning = errors.New("tailscale is not running")

var tailscaleCert = &tailscaleCertificate{
	fetch:    fetchTailscaleCertificate,
	now:      time.Now,
	runFetch: func(f func()) { go f() },
	after:    func(d time.Duration, f func()) { time.AfterFunc(d, f) },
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

func runTailscaleCertRenewal() {
	ticker := time.NewTicker(tailscaleCertRenewEvery)
	defer ticker.Stop()
	for range ticker.C {
		tailscaleCert.ensure(false)
	}
}

func (t *tailscaleCertificate) setDomain(domain string) {
	t.mu.Lock()
	if domain != t.domain {
		t.domain = domain
		t.cert = nil
		t.failures = 0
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
	if t.cert != nil && !t.valid() {
		t.cert = nil
		t.state = TailscaleCertState{}
	}
	recently := t.now().Sub(t.asked) < tailscaleCertRenewEvery
	waitAfterFailure := t.state.State == "failed" && !retry && t.now().Before(t.retryAt)
	if t.cert != nil && (!t.needsRenewal() || recently) || waitAfterFailure {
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
	broadcastTLSState()

	t.runFetch(func() { t.fetchFor(domain) })
}

func (t *tailscaleCertificate) valid() bool {
	return t.cert != nil && (t.cert.Leaf == nil || t.now().Before(t.cert.Leaf.NotAfter))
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
		t.ensure(false)
		return
	}
	var retryIn time.Duration
	switch {
	case err == nil:
		t.cert = cert
		t.failures = 0
		t.state = TailscaleCertState{State: "on", Domain: domain}
	case t.cert != nil:
		websecureLogger.Warn().Err(err).Str("domain", domain).Msg("failed to renew the Tailscale certificate")
	default:
		t.state = TailscaleCertState{State: "failed", Domain: domain, Error: err.Error()}
		if limit, ok := tailscale.CertificateRetryAfter(err); ok {
			retryIn = cmp.Or(limit, tailscaleCertRenewEvery)
			t.state.RetryAfter = t.now().Add(retryIn)
		} else {
			retryIn = min(tailscaleCertRetryFirst<<min(t.failures, 10), tailscaleCertRenewEvery)
			t.failures++
		}
		t.retryAt = t.now().Add(retryIn)
		websecureLogger.Warn().Err(err).Str("domain", domain).Dur("retryIn", retryIn).Msg("failed to get the Tailscale certificate")
	}
	t.mu.Unlock()
	broadcastTLSState()
	if retryIn > 0 {
		t.after(retryIn, func() { t.ensure(false) })
	}
}

func (t *tailscaleCertificate) certificateFor(serverName string) *tls.Certificate {
	t.mu.Lock()
	cert := t.cert
	expired := cert != nil && !t.valid()
	matches := cert != nil && strings.EqualFold(strings.TrimSuffix(serverName, "."), t.domain)
	renew := matches && t.needsRenewal()
	t.mu.Unlock()
	if renew {
		t.ensure(false)
	}
	if !matches || expired {
		return nil
	}
	return cert
}

func (t *tailscaleCertificate) httpsRedirect(r *http.Request) string {
	if r.TLS != nil || config.TLSMode != tlsModeTailscale || !isPageLoad(r) {
		return ""
	}
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.valid() || !strings.EqualFold(strings.TrimSuffix(host, "."), t.domain) {
		return ""
	}
	return "https://" + t.domain + r.URL.RequestURI()
}

func isPageLoad(r *http.Request) bool {
	return (r.Method == http.MethodGet || r.Method == http.MethodHead) &&
		strings.Contains(r.Header.Get("Accept"), "text/html")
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
