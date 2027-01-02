package kvm

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"os"
	"sort"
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

// extraCALoaded holds the fingerprints of the extra CAs the app loaded at startup.
var extraCALoaded []string

// extraCAs reports what was read from the extra CA file.
type extraCAs struct {
	added   int // certificates that are new to the pool
	skipped int // CERTIFICATE blocks not added: unparsable, not a CA, a duplicate or already compiled in
	// fingerprints of the added certificates, sorted
	fingerprints []string
}

// extraCAProblem says why a certificate in the extra CA file is not used.
type extraCAProblem string

const (
	extraCAUsable    extraCAProblem = ""
	extraCAInvalid   extraCAProblem = "invalid"   // the block is not a certificate
	extraCANotCA     extraCAProblem = "not_ca"    // the certificate is not a certificate authority
	extraCADuplicate extraCAProblem = "duplicate" // listed before in the same file
	extraCABuiltIn   extraCAProblem = "builtin"   // already one of the compiled-in roots
)

// extraCAEntry is one CERTIFICATE block of the file.
type extraCAEntry struct {
	cert    *x509.Certificate // nil if the block is invalid
	problem extraCAProblem
}

// parseExtraCAs reads the CERTIFICATE blocks of a PEM text and decides which
// the app uses. other counts the blocks of any other type (a private key, for
// example), which are never used. This is the one rule for the loader and for
// the settings RPCs, so the UI never accepts what the loader would skip.
// malformed counts the BEGIN lines that did not start a readable PEM block:
// the loader ignores them, the settings RPCs refuse them.
func parseExtraCAs(data []byte) (entries []extraCAEntry, other, malformed int) {
	begins := bytes.Count(data, []byte("-----BEGIN "))
	blocks := 0
	known := make(map[string]bool, len(rootcerts.Certs()))
	builtIn := make(map[string]bool, len(rootcerts.Certs()))
	for _, c := range rootcerts.Certs() {
		builtIn[string(c.DER)] = true
	}
	for {
		var block *pem.Block
		block, data = pem.Decode(data)
		if block == nil {
			return entries, other, max(0, begins-blocks)
		}
		blocks++
		if block.Type != "CERTIFICATE" {
			other++
			continue
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		entry := extraCAEntry{cert: cert}
		switch {
		case err != nil:
			entry = extraCAEntry{problem: extraCAInvalid}
		case !cert.IsCA:
			entry.problem = extraCANotCA
		case known[string(cert.Raw)]:
			entry.problem = extraCADuplicate
		case builtIn[string(cert.Raw)]:
			entry.problem = extraCABuiltIn
		default:
			known[string(cert.Raw)] = true
		}
		entries = append(entries, entry)
	}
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

	var res extraCAs
	var certs []*x509.Certificate
	entries, _, _ := parseExtraCAs(data)
	for _, entry := range entries {
		if entry.problem != extraCAUsable {
			res.skipped++
			continue
		}
		certs = append(certs, entry.cert)
		res.fingerprints = append(res.fingerprints, extraCAFingerprint(entry.cert))
	}
	sort.Strings(res.fingerprints)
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

// Why readExtraCAFileReason did not return the content of the file.
const (
	extraCAFileAbsent     = "absent"      // there is no file
	extraCAFileNotRegular = "not_regular" // a symbolic link, FIFO, device or directory
	extraCAFileTooLarge   = "too_large"   // larger than extraCAMaxBytes
	extraCAFileUnreadable = "unreadable"  // any other failure
)

// readExtraCAFile returns the content of a regular file of at most
// extraCAMaxBytes, or nil. It never blocks on a special file and does not
// follow a symbolic link.
func readExtraCAFile(path string) []byte {
	data, _ := readExtraCAFileReason(path)
	return data
}

// readExtraCAFileReason is readExtraCAFile with the reason it returned nothing.
func readExtraCAFileReason(path string) ([]byte, string) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		switch {
		case errors.Is(err, os.ErrNotExist):
			return nil, extraCAFileAbsent
		case errors.Is(err, syscall.ELOOP):
			return nil, extraCAFileNotRegular
		}
		return nil, extraCAFileUnreadable
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		return nil, extraCAFileNotRegular
	}
	// Read one byte more than the limit to tell a file that is too large from one that fits.
	data, err := io.ReadAll(io.LimitReader(f, extraCAMaxBytes+1))
	if err != nil {
		return nil, extraCAFileUnreadable
	}
	if len(data) > extraCAMaxBytes {
		return nil, extraCAFileTooLarge
	}
	return data, ""
}

// installRootCAs sets the roots that outbound TLS verifies against: the
// fallback roots (used where the OS has no certificate bundle) and
// http.DefaultTransport. It must run before anything that makes HTTP
// requests or starts a goroutine that may make them.
func installRootCAs() {
	pool, extra := rootPoolWithExtraCA(extraCAPath)
	extraCALoaded = extra.fingerprints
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
