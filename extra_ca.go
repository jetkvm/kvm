package kvm

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"io"
	"net/http"
	"os"
	"syscall"

	"github.com/gwatts/rootcerts"
)

// extraCAPath is an optional PEM file with additional CA certificates. They are
// trusted for all outbound TLS from the device, next to the compiled-in public
// roots: everything that uses http.DefaultTransport (cloud, OIDC, OTA,
// downloads, the Tailscale control connection, ...) and the fallback roots
// (NetBird gRPC and relay). The one exception is MQTT, which stays on the
// compiled-in roots.
//
// The file is a trust anchor list, so whoever can write it, or replace it or
// its directory, can make the device trust a CA. Keep the file and its
// directory owned by root and not writable by group or others (mode 0600 or
// 0644). Only a regular file is read: a symbolic link, FIFO, device or
// directory is ignored.
var extraCAPath = "/userdata/jetkvm/extra-ca.pem"

const extraCAMaxBytes = 1 << 20

// extraCAs reports what was read from the extra CA file.
type extraCAs struct {
	added   int // certificates that are new to the pool
	skipped int // CERTIFICATE blocks not added: unparsable, not a CA, a duplicate or already compiled in
}

// rootPoolWithExtraCA returns the compiled-in root pool plus the CA
// certificates in the PEM file at path. A missing, unreadable, special,
// oversized, empty or unparsable file adds nothing and returns the compiled-in
// pool itself. Entries that are not usable are skipped. The shared
// compiled-in pool is never modified.
func rootPoolWithExtraCA(path string) (*x509.CertPool, extraCAs) {
	base := rootcerts.ServerCertPool()
	data := readExtraCAFile(path)
	if len(data) == 0 {
		return base, extraCAs{}
	}

	known := make(map[string]bool, len(rootcerts.Certs()))
	for _, c := range rootcerts.Certs() {
		known[string(c.DER)] = true
	}

	var res extraCAs
	var certs []*x509.Certificate
	for {
		var block *pem.Block
		block, data = pem.Decode(data)
		if block == nil {
			break
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil || !cert.IsCA || known[string(cert.Raw)] {
			res.skipped++
			continue
		}
		known[string(cert.Raw)] = true
		certs = append(certs, cert)
	}
	res.added = len(certs)
	if res.added == 0 {
		return base, res
	}
	// Clone: ServerCertPool is shared (MQTT uses it too), so it must not be modified.
	pool := base.Clone()
	for _, cert := range certs {
		pool.AddCert(cert)
	}
	return pool, res
}

// readExtraCAFile returns the content of a regular file of at most
// extraCAMaxBytes, or nil. It never blocks on a special file and does not
// follow a symbolic link.
func readExtraCAFile(path string) []byte {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		return nil
	}
	// Read one byte more than the limit to tell a file that is too large from one that fits.
	data, err := io.ReadAll(io.LimitReader(f, extraCAMaxBytes+1))
	if err != nil || len(data) > extraCAMaxBytes {
		return nil
	}
	return data
}

// installRootCAs sets the roots that outbound TLS verifies against: the
// fallback roots (used where the OS has no certificate bundle) and
// http.DefaultTransport. It must run before anything that makes HTTP
// requests or starts a goroutine that may make them.
func installRootCAs() {
	pool, extra := rootPoolWithExtraCA(extraCAPath)
	x509.SetFallbackRoots(pool)
	if err := rootcerts.UpdateDefaultTransport(); err != nil {
		logger.Warn().Err(err).Msg("failed to load Root CA certificates")
	}
	useRootPoolForDefaultTransport(pool)
	logger.Info().
		Int("ca_certs_loaded", len(rootcerts.Certs())).
		Msg("loaded Root CA certificates")
	if extra.added > 0 || extra.skipped > 0 {
		logger.Info().
			Str("path", extraCAPath).
			Int("added", extra.added).
			Int("skipped", extra.skipped).
			Msg("loaded extra CA certificates")
	}
}

// useRootPoolForDefaultTransport makes http.DefaultTransport verify servers
// against pool.
func useRootPoolForDefaultTransport(pool *x509.CertPool) {
	t, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return
	}
	if t.TLSClientConfig == nil {
		t.TLSClientConfig = &tls.Config{}
	}
	t.TLSClientConfig.RootCAs = pool
}
