package kvm

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/gwatts/rootcerts"
)

type testCert struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	pem  []byte
}

func newTestCert(t *testing.T, name string, isCA bool, parent *testCert) *testCert {
	t.Helper()
	return newTestCertValid(t, name, isCA, parent, time.Now().Add(-time.Hour), time.Now().Add(time.Hour))
}

func newTestCertValid(t *testing.T, name string, isCA bool, parent *testCert, notBefore, notAfter time.Time) *testCert {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(time.Now().UnixNano()),
		Subject:               pkix.Name{CommonName: name},
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		BasicConstraintsValid: true,
		IsCA:                  isCA,
	}
	if isCA {
		tmpl.KeyUsage = x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature
	} else {
		tmpl.KeyUsage = x509.KeyUsageDigitalSignature
		tmpl.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
		tmpl.DNSNames = []string{"localhost"}
		tmpl.IPAddresses = []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")}
	}
	signer, signerKey := tmpl, key
	if parent != nil {
		signer, signerKey = parent.cert, parent.key
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, signer, &key.PublicKey, signerKey)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return &testCert{cert, key, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})}
}

func (c *testCert) tlsCert() tls.Certificate {
	return tls.Certificate{Certificate: [][]byte{c.cert.Raw}, PrivateKey: c.key}
}

func writeTestFile(t *testing.T, data ...[]byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "extra-ca.pem")
	if err := os.WriteFile(p, []byte(strings.Join(func() []string {
		var parts []string
		for _, d := range data {
			parts = append(parts, string(d))
		}
		return parts
	}(), "")), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func badDER() []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: []byte("junk")})
}

func TestRootPoolWithExtraCAUnusableFilesChangeNothing(t *testing.T) {
	snapshot := rootcerts.ServerCertPool().Clone()
	ca := newTestCert(t, "ca", true, nil)

	fifo := filepath.Join(t.TempDir(), "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link.pem")
	if err := os.Symlink(writeTestFile(t, ca.pem), link); err != nil {
		t.Fatal(err)
	}
	oversized := writeTestFile(t, ca.pem, []byte(strings.Repeat("# padding\n", extraCAMaxBytes/10+1)))

	cases := map[string]string{
		"absent":    filepath.Join(t.TempDir(), "missing.pem"),
		"empty":     writeTestFile(t),
		"garbage":   writeTestFile(t, []byte("not a certificate\n")),
		"bad DER":   writeTestFile(t, badDER()),
		"directory": t.TempDir(),
		"fifo":      fifo,
		"symlink":   link,
		"oversized": oversized,
	}
	for name, path := range cases {
		t.Run(name, func(t *testing.T) {
			done := make(chan struct{})
			go func() {
				defer close(done)
				pool, res := rootPoolWithExtraCA(path)
				if res.added != 0 || !pool.Equal(snapshot) {
					t.Errorf("added %d, pool equals the compiled-in roots: %v", res.added, pool.Equal(snapshot))
				}
			}()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("blocked")
			}
		})
	}
}

func TestRootPoolWithExtraCALoadsOnlyNewCAs(t *testing.T) {
	snapshot := rootcerts.ServerCertPool().Clone()
	a := newTestCert(t, "a", true, nil)
	b := newTestCert(t, "b", true, nil)
	c := newTestCert(t, "c", true, nil)
	leaf := newTestCert(t, "leaf", false, a)
	embedded := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: rootcerts.Certs()[0].DER})

	t.Run("several", func(t *testing.T) {
		pool, res := rootPoolWithExtraCA(writeTestFile(t, []byte("# comment\n"), a.pem, b.pem, c.pem))
		want := snapshot.Clone()
		want.AddCert(a.cert)
		want.AddCert(b.cert)
		want.AddCert(c.cert)
		if res.added != 3 || res.skipped != 0 || !pool.Equal(want) {
			t.Fatalf("got %+v", res)
		}
	})
	t.Run("mixed valid and invalid", func(t *testing.T) {
		file := writeTestFile(t, []byte("junk before\n"), badDER(), a.pem, leaf.pem, a.pem, embedded,
			pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte("x")}), b.pem)
		pool, res := rootPoolWithExtraCA(file)
		want := snapshot.Clone()
		want.AddCert(a.cert)
		want.AddCert(b.cert)
		// skipped: bad DER, non-CA leaf, duplicate of a, certificate already compiled in
		if res.added != 2 || res.skipped != 4 || !pool.Equal(want) {
			t.Fatalf("got %+v", res)
		}
	})
	t.Run("only a non-CA", func(t *testing.T) {
		pool, res := rootPoolWithExtraCA(writeTestFile(t, leaf.pem))
		if res.added != 0 || res.skipped != 1 || !pool.Equal(snapshot) {
			t.Fatalf("got %+v", res)
		}
	})
	t.Run("shared pool untouched", func(t *testing.T) {
		if !rootcerts.ServerCertPool().Equal(snapshot) {
			t.Fatal("the shared compiled-in pool was modified")
		}
		if _, err := a.cert.Verify(x509.VerifyOptions{Roots: rootcerts.ServerCertPool()}); err == nil {
			t.Fatal("a loaded CA is trusted through the shared pool")
		}
	})
}

// A request through http.DefaultTransport, as the app configures it, trusts a
// server signed by the extra CA only when the file lists that CA.
func TestDefaultTransportTrustsExtraCAOnlyWithTheFile(t *testing.T) {
	tr, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		t.Skip("default transport is not an *http.Transport")
	}
	saved := tr.TLSClientConfig
	defer func() {
		tr.CloseIdleConnections()
		tr.TLSClientConfig = saved
	}()

	ca := newTestCert(t, "test ca", true, nil)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{newTestCert(t, "server", false, ca).tlsCert()}}
	srv.StartTLS()
	defer srv.Close()

	get := func(file string) error {
		tr.TLSClientConfig = nil
		pool, _ := rootPoolWithExtraCA(file)
		useRootPoolForDefaultTransport(pool)
		tr.CloseIdleConnections()
		resp, err := http.Get(srv.URL)
		if err == nil {
			resp.Body.Close()
		}
		return err
	}
	if err := get(filepath.Join(t.TempDir(), "missing.pem")); err == nil {
		t.Fatal("server signed by the test CA is trusted without the file")
	}
	if err := get(writeTestFile(t, ca.pem)); err != nil {
		t.Fatalf("server signed by the test CA is not trusted with the file: %v", err)
	}
}

const (
	wantTrusted          = "trusted"
	wantUnknownAuthority = "unknown-authority"
)

// SetFallbackRoots can be called once per process, so installRootCAs runs in a
// fresh process. GODEBUG=x509usefallbackroots=1 makes Go use the fallback
// roots as on a device without an OS certificate bundle.
func TestInstallRootCAsFallbackRoots(t *testing.T) {
	if path := os.Getenv("EXTRA_CA_TEST_FILE"); path != "" {
		extraCAPath = path
		installRootCAs()
		leaf, err := x509.ParseCertificate(mustDER(t, os.Getenv("EXTRA_CA_TEST_LEAF")))
		if err != nil {
			t.Fatal(err)
		}
		check := func(name string, roots *x509.CertPool, want string) {
			t.Helper()
			_, err := leaf.Verify(x509.VerifyOptions{DNSName: "localhost", Roots: roots})
			switch want {
			case wantTrusted:
				if err != nil {
					t.Fatalf("%s: %v", name, err)
				}
			case wantUnknownAuthority:
				var unknown x509.UnknownAuthorityError
				if !errors.As(err, &unknown) {
					t.Fatalf("%s: got %v, want x509.UnknownAuthorityError", name, err)
				}
			default:
				t.Fatalf("unknown expected outcome %q", want)
			}
		}
		check("default roots", nil, os.Getenv("EXTRA_CA_TEST_WANT"))
		tr, ok := http.DefaultTransport.(*http.Transport)
		if !ok || tr.TLSClientConfig == nil || tr.TLSClientConfig.RootCAs == nil {
			t.Fatal("installRootCAs did not configure the default transport's root pool")
		}
		check("HTTP transport", tr.TLSClientConfig.RootCAs, os.Getenv("EXTRA_CA_TEST_HTTP_WANT"))
		return
	}

	ca := newTestCert(t, "test ca", true, nil)
	leaf := newTestCert(t, "server", false, ca)
	leafPEM := string(leaf.pem)
	file := writeTestFile(t, ca.pem)
	missing := filepath.Join(t.TempDir(), "missing.pem")

	// The child checks the verification outcome, so it must always exit cleanly.
	run := func(t *testing.T, godebug, path, want, wantHTTP string) {
		t.Helper()
		cmd := exec.Command(os.Args[0], "-test.run=^TestInstallRootCAsFallbackRoots$")
		cmd.Env = append(os.Environ(), "EXTRA_CA_TEST_FILE="+path, "EXTRA_CA_TEST_LEAF="+leafPEM,
			"EXTRA_CA_TEST_WANT="+want, "EXTRA_CA_TEST_HTTP_WANT="+wantHTTP, "GODEBUG="+godebug)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("child failed: %v\n%s", err, out)
		}
	}

	t.Run("no system store: fallback roots", func(t *testing.T) {
		run(t, "x509usefallbackroots=1", file, wantTrusted, wantTrusted)
		run(t, "x509usefallbackroots=1", missing, wantUnknownAuthority, wantUnknownAuthority)
	})
	t.Run("system store present: not added to it", func(t *testing.T) {
		if _, err := os.Stat("/etc/ssl/certs"); err != nil {
			t.Skip("no system certificate store on this machine")
		}
		// The explicit HTTP pool still includes the extra CA even with a system store.
		run(t, "", file, wantUnknownAuthority, wantTrusted)
	})
}

func mustDER(t *testing.T, pemText string) []byte {
	t.Helper()
	block, _ := pem.Decode([]byte(pemText))
	if block == nil {
		t.Fatal("no PEM block")
	}
	return block.Bytes
}
