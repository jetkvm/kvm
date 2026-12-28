package kvm

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jetkvm/kvm/internal/tailscale"
)

const testTailnetName = "jetkvm.tail4f2a9c.ts.net"

var testNow = time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

type certFixture struct {
	t        *tailscaleCertificate
	pending  []func()
	requests []string
	results  []certResult
	now      time.Time
	retries  []time.Duration
	retry    func()
}

type certResult struct {
	cert *tls.Certificate
	err  error
}

func newCertFixture(t *testing.T, mode string) *certFixture {
	t.Helper()
	previousConfig := config
	t.Cleanup(func() { config = previousConfig })
	defaults := getDefaultConfig()
	config = &defaults
	config.TLSMode = mode

	f := &certFixture{now: testNow}
	f.t = &tailscaleCertificate{
		fetch: func(_ context.Context, domain string) (*tls.Certificate, error) {
			f.requests = append(f.requests, domain)
			r := f.results[0]
			f.results = f.results[1:]
			return r.cert, r.err
		},
		now:      func() time.Time { return f.now },
		runFetch: func(run func()) { f.pending = append(f.pending, run) },
		after: func(d time.Duration, run func()) {
			f.retries = append(f.retries, d)
			f.retry = run
		},
	}
	return f
}

func (f *certFixture) finishFetches() {
	pending := f.pending
	f.pending = nil
	for _, run := range pending {
		run()
	}
}

func certValidFor(t *testing.T, name string, d time.Duration) *tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: name},
		DNSNames:     []string{name},
		NotBefore:    testNow.Add(-time.Hour),
		NotAfter:     testNow.Add(d),
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	require.NoError(t, err)
	leaf, err := x509.ParseCertificate(der)
	require.NoError(t, err)
	return &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}
}

func runningStatus(certDomains ...string) *tailscale.Status {
	return &tailscale.Status{Builtin: true, Running: true, CertDomains: certDomains}
}

func TestTailscaleCertDomainNeedsARunningBuiltinClientWithCertDomains(t *testing.T) {
	assert.Equal(t, testTailnetName, tailscaleCertDomain(runningStatus(testTailnetName)))
	assert.Empty(t, tailscaleCertDomain(runningStatus()))
	assert.Empty(t, tailscaleCertDomain(&tailscale.Status{Builtin: true, CertDomains: []string{testTailnetName}}))
	assert.Empty(t, tailscaleCertDomain(&tailscale.Status{Running: true, CertDomains: []string{testTailnetName}}))
	assert.Empty(t, tailscaleCertDomain(nil))
}

func TestTailscaleCertIsNotFetchedInOtherModes(t *testing.T) {
	f := newCertFixture(t, "self-signed")

	f.t.setDomain(testTailnetName)

	assert.Empty(t, f.pending)
	assert.Nil(t, f.t.snapshot())
}

func TestTailscaleCertServesOnlyItsOwnName(t *testing.T) {
	f := newCertFixture(t, tlsModeTailscale)
	cert := certValidFor(t, testTailnetName, 89*24*time.Hour)
	f.results = []certResult{{cert: cert}}

	f.t.setDomain(testTailnetName)
	assert.Equal(t, "getting", f.t.snapshot().State)
	assert.Nil(t, f.t.certificateFor(testTailnetName))

	f.finishFetches()

	assert.Equal(t, &TailscaleCertState{State: "on", Domain: testTailnetName}, f.t.snapshot())
	assert.Same(t, cert, f.t.certificateFor(testTailnetName))
	assert.Same(t, cert, f.t.certificateFor("JetKVM.tail4f2a9c.ts.net."))
	assert.Nil(t, f.t.certificateFor("jetkvm.local"))
	assert.Nil(t, f.t.certificateFor(""))
	assert.Equal(t, []string{testTailnetName}, f.requests)
}

func TestTailscaleCertFailureWaitsForARetry(t *testing.T) {
	f := newCertFixture(t, tlsModeTailscale)
	f.results = []certResult{{err: errors.New("acme: timeout")}, {cert: certValidFor(t, testTailnetName, 89*24*time.Hour)}}

	f.t.setDomain(testTailnetName)
	f.finishFetches()
	assert.Equal(t, "failed", f.t.snapshot().State)
	assert.Equal(t, "acme: timeout", f.t.snapshot().Error)

	f.t.setDomain(testTailnetName)
	f.t.certificateFor(testTailnetName)
	assert.Empty(t, f.pending)

	f.t.ensure(true)
	assert.Equal(t, "getting", f.t.snapshot().State)
	f.finishFetches()
	assert.Equal(t, "on", f.t.snapshot().State)
	assert.Len(t, f.requests, 2)
}

func TestTailscaleCertFromAPreviousNameIsDropped(t *testing.T) {
	f := newCertFixture(t, tlsModeTailscale)
	f.results = []certResult{{cert: certValidFor(t, testTailnetName, 89*24*time.Hour)}}

	f.t.setDomain(testTailnetName)
	f.t.setDomain("")
	f.finishFetches()

	assert.Nil(t, f.t.snapshot())
	assert.Nil(t, f.t.certificateFor(testTailnetName))
}

func TestTailscaleCertIsFetchedForANameThatChangedDuringARequest(t *testing.T) {
	f := newCertFixture(t, tlsModeTailscale)
	const renamed = "jetkvm-2.tail1a2b3.ts.net"
	f.results = []certResult{
		{cert: certValidFor(t, testTailnetName, 89*24*time.Hour)},
		{cert: certValidFor(t, renamed, 89*24*time.Hour)},
	}

	f.t.setDomain(testTailnetName)
	f.t.setDomain(renamed)
	f.finishFetches()
	f.finishFetches()

	assert.Equal(t, []string{testTailnetName, renamed}, f.requests)
	assert.NotNil(t, f.t.certificateFor(renamed))
	assert.Equal(t, "on", f.t.snapshot().State)
}

func TestTailscaleCertRenewsNearExpiryAndKeepsTheOldOneOnFailure(t *testing.T) {
	f := newCertFixture(t, tlsModeTailscale)
	old := certValidFor(t, testTailnetName, 20*24*time.Hour)
	renewed := certValidFor(t, testTailnetName, 89*24*time.Hour)
	f.results = []certResult{{cert: old}, {err: errors.New("acme: down")}, {cert: renewed}}

	f.t.setDomain(testTailnetName)
	f.finishFetches()

	assert.Same(t, old, f.t.certificateFor(testTailnetName))
	assert.Empty(t, f.pending)

	f.now = testNow.Add(time.Hour)
	assert.Same(t, old, f.t.certificateFor(testTailnetName))
	assert.Len(t, f.pending, 1)
	assert.Same(t, old, f.t.certificateFor(testTailnetName))
	assert.Len(t, f.pending, 1)
	f.finishFetches()
	assert.Equal(t, "on", f.t.snapshot().State)

	assert.Same(t, old, f.t.certificateFor(testTailnetName))
	assert.Empty(t, f.pending)

	f.now = testNow.Add(2 * time.Hour)
	assert.Same(t, old, f.t.certificateFor(testTailnetName))
	f.finishFetches()
	assert.Same(t, renewed, f.t.certificateFor(testTailnetName))
	assert.Empty(t, f.pending)
}

func TestTailscaleCertRenewsWithoutIncomingRequests(t *testing.T) {
	f := newCertFixture(t, tlsModeTailscale)
	renewed := certValidFor(t, testTailnetName, 89*24*time.Hour)
	f.results = []certResult{{cert: certValidFor(t, testTailnetName, 31*24*time.Hour)}, {cert: renewed}}
	f.t.setDomain(testTailnetName)
	f.finishFetches()

	f.t.ensure(false)
	assert.Empty(t, f.pending)

	f.now = testNow.Add(2 * 24 * time.Hour)
	f.t.ensure(false)
	f.finishFetches()
	assert.Same(t, renewed, f.t.certificateFor(testTailnetName))
}

func TestTailscaleCertFailureAtBootIsRetriedInSeconds(t *testing.T) {
	f := newCertFixture(t, tlsModeTailscale)
	f.results = []certResult{{err: errors.New("lookup acme-v02.api.letsencrypt.org on [::1]:53: connection refused")}, {cert: certValidFor(t, testTailnetName, 89*24*time.Hour)}}
	f.t.setDomain(testTailnetName)
	f.finishFetches()
	require.Equal(t, []time.Duration{5 * time.Second}, f.retries)

	f.now = testNow.Add(4 * time.Second)
	f.t.ensure(false)
	assert.Empty(t, f.pending)

	f.now = testNow.Add(5 * time.Second)
	f.retry()
	f.finishFetches()
	assert.Equal(t, "on", f.t.snapshot().State)
	assert.Len(t, f.retries, 1)
}

func TestTailscaleCertFailuresAreRetriedLessOftenUpToOnceAnHour(t *testing.T) {
	f := newCertFixture(t, tlsModeTailscale)
	for range 12 {
		f.results = append(f.results, certResult{err: errors.New("acme: timeout")})
	}
	f.t.setDomain(testTailnetName)
	f.finishFetches()
	for len(f.retries) < 12 {
		f.now = f.now.Add(f.retries[len(f.retries)-1])
		f.retry()
		f.finishFetches()
	}

	assert.Equal(t, []time.Duration{5 * time.Second, 10 * time.Second, 20 * time.Second}, f.retries[:3])
	assert.Equal(t, []time.Duration{time.Hour, time.Hour}, f.retries[10:])
}

func TestTailscaleCertRetriesStartOverForANewName(t *testing.T) {
	f := newCertFixture(t, tlsModeTailscale)
	f.results = []certResult{{err: errors.New("acme: timeout")}, {err: errors.New("acme: timeout")}, {err: errors.New("acme: timeout")}}
	f.t.setDomain(testTailnetName)
	f.finishFetches()
	f.now = f.now.Add(5 * time.Second)
	f.retry()
	f.finishFetches()

	f.t.setDomain("renamed.tail1234.ts.net")
	f.finishFetches()
	assert.Equal(t, []time.Duration{5 * time.Second, 10 * time.Second, 5 * time.Second}, f.retries)
}

func pageLoad(url string) *http.Request {
	r := httptest.NewRequest("GET", url, nil)
	r.Header.Set("Accept", "text/html,application/xhtml+xml,*/*;q=0.8")
	return r
}

func TestTailscaleCertIsNotServedOnceItExpired(t *testing.T) {
	f := newCertFixture(t, tlsModeTailscale)
	f.results = []certResult{{cert: certValidFor(t, testTailnetName, 2*time.Hour)}, {err: errors.New("acme: down")}}
	f.t.setDomain(testTailnetName)
	f.finishFetches()
	plain := pageLoad("http://" + testTailnetName + "/")
	assert.NotEmpty(t, f.t.httpsRedirect(plain))

	f.now = testNow.Add(3 * time.Hour)

	assert.Nil(t, f.t.certificateFor(testTailnetName))
	assert.Empty(t, f.t.httpsRedirect(plain))
	f.finishFetches()
	assert.Equal(t, "failed", f.t.snapshot().State)
}

func TestTailscaleNameRedirectsPageLoadsToHTTPSOnceTheCertIsThere(t *testing.T) {
	f := newCertFixture(t, tlsModeTailscale)
	f.results = []certResult{{cert: certValidFor(t, testTailnetName, 89*24*time.Hour)}}
	f.t.setDomain(testTailnetName)

	plain := pageLoad("http://" + testTailnetName + "/devices/local?x=1")
	assert.Empty(t, f.t.httpsRedirect(plain))

	f.finishFetches()

	assert.Equal(t, "https://"+testTailnetName+"/devices/local?x=1", f.t.httpsRedirect(plain))
	assert.Equal(t, "https://"+testTailnetName+"/", f.t.httpsRedirect(pageLoad("http://"+testTailnetName+":80/")))
	assert.Empty(t, f.t.httpsRedirect(pageLoad("http://192.168.1.64/")))
	assert.Empty(t, f.t.httpsRedirect(pageLoad("https://"+testTailnetName+"/")))

	for _, client := range []*http.Request{
		httptest.NewRequest("POST", "http://"+testTailnetName+"/api/mcp", nil),
		httptest.NewRequest("GET", "http://"+testTailnetName+"/api/screenshot", nil),
		httptest.NewRequest("GET", "http://"+testTailnetName+"/metrics", nil),
	} {
		assert.Empty(t, f.t.httpsRedirect(client), client.URL.Path)
	}

	config.TLSMode = "self-signed"
	assert.Empty(t, f.t.httpsRedirect(plain))
}
