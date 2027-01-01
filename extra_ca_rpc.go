package kvm

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// The settings RPCs for the extra CA file. They read and write the same file
// that the loader in extra_ca.go reads at startup, and use its parser, so a
// file changed over SSH shows up here and the UI never accepts what the
// loader would skip.
//
// The file and its directory are trusted to be controlled by root (see
// extraCAPath). The RPCs are serialised with each other by extraCAMu, and the
// file is replaced by an atomic rename, but nothing coordinates them with a
// writer over SSH: the last rename wins. The final path component is never
// followed if it is a symbolic link, but the directory path is used as given.

// Limits of what the settings page manages. The loader accepts a file of up to
// extraCAMaxBytes; the page keeps requests and responses far below the 256 KiB
// that a WebRTC data channel is guaranteed to carry.
const (
	extraCAMaxInput  = 128 << 10 // bytes of PEM text the page may send
	extraCAMaxCerts  = 16        // certificates in one saved bundle
	extraCAMaxListed = 64        // certificates reported for a file placed over SSH
)

// Codes of ExtraCACheck.Error. The web UI turns them into messages.
const (
	extraCAErrEmpty      = "empty"       // no text
	extraCAErrTooLarge   = "too_large"   // more than extraCAMaxInput bytes
	extraCAErrTooMany    = "too_many"    // more than extraCAMaxCerts certificates
	extraCAErrInvalid    = "invalid"     // no certificate, or a block that is not one
	extraCAErrMalformed  = "malformed"   // text that starts a PEM block but is not one
	extraCAErrOtherBlock = "other_block" // a PEM block that is not a certificate, such as a private key
	extraCAErrNotCA      = "not_ca"      // a certificate that is not a certificate authority
	extraCAErrDuplicate  = "duplicate"   // the same certificate twice
	extraCAErrBuiltIn    = "builtin"     // a certificate that the app trusts already
)

// Values of ExtraCAState.Status.
const (
	extraCAStatusAbsent   = "absent"   // no file
	extraCAStatusOK       = "ok"       // the loader uses at least one certificate in it
	extraCAStatusUnusable = "unusable" // a file the loader adds nothing from
)

// extraCAFileNoUsable is the Reason of a readable file without a usable certificate.
const extraCAFileNoUsable = "no_usable"

type ExtraCACertificate struct {
	Subject     string    `json:"subject"`
	Issuer      string    `json:"issuer"`
	NotBefore   time.Time `json:"notBefore"`
	NotAfter    time.Time `json:"notAfter"`
	Fingerprint string    `json:"fingerprint"` // SHA-256 of the DER, upper case hex pairs separated by colons
	IsCA        bool      `json:"isCA"`
	Problem     string    `json:"problem,omitempty"` // one of the extraCAProblem values: why the app does not use it
}

// ExtraCACheck is what checkExtraCA found. Error is empty if the text can be saved.
type ExtraCACheck struct {
	Certificates []ExtraCACertificate `json:"certificates"`
	Error        string               `json:"error,omitempty"`
	Now          time.Time            `json:"now"` // the device clock, which decides what is expired
}

// ExtraCAState is the extra CA file as it is now.
type ExtraCAState struct {
	Status        string               `json:"status"`           // absent, ok or unusable
	Reason        string               `json:"reason,omitempty"` // why an unusable file is, see extraCAFile* and extraCAFileNoUsable
	Certificates  []ExtraCACertificate `json:"certificates"`     // at most extraCAMaxListed, in file order, skipped ones included
	Total         int                  `json:"total"`            // certificates in the file
	Unreadable    int                  `json:"unreadable"`       // invalid, malformed or non-certificate blocks, not listed
	CanRemove     bool                 `json:"canRemove"`        // the file is a regular file, so Remove can delete it
	Path          string               `json:"path"`
	RestartNeeded bool                 `json:"restartNeeded"` // the usable certificates differ from what the running app loaded
	Loaded        int                  `json:"loaded"`        // certificates the running app loaded
	Now           time.Time            `json:"now"`
}

var extraCAMu sync.Mutex

// extraCAResetting is set, under extraCAMu, once a factory reset has started to
// remove user data. A later save would restore the previous owner's CA.
var extraCAResetting bool

// extraCASyncDir flushes a directory. Tests replace it to inject failures.
var extraCASyncDir = syncDir

func extraCAFingerprint(cert *x509.Certificate) string {
	sum := sha256.Sum256(cert.Raw)
	hexSum := strings.ToUpper(hex.EncodeToString(sum[:]))
	pairs := make([]string, 0, len(sum))
	for i := 0; i < len(hexSum); i += 2 {
		pairs = append(pairs, hexSum[i:i+2])
	}
	return strings.Join(pairs, ":")
}

func extraCADetails(entries []extraCAEntry, limit int) []ExtraCACertificate {
	out := make([]ExtraCACertificate, 0, min(len(entries), limit))
	for _, entry := range entries {
		if entry.cert == nil {
			continue
		}
		if len(out) == limit {
			break
		}
		out = append(out, ExtraCACertificate{
			Subject:     extraCAName(entry.cert.RawSubject, entry.cert.Subject),
			Issuer:      extraCAName(entry.cert.RawIssuer, entry.cert.Issuer),
			NotBefore:   entry.cert.NotBefore.UTC(),
			NotAfter:    entry.cert.NotAfter.UTC(),
			Fingerprint: extraCAFingerprint(entry.cert),
			IsCA:        entry.cert.IsCA,
			Problem:     string(entry.problem),
		})
	}
	return out
}

// extraCACandidate is a text that checkExtraCA accepted, with the file it would write.
type extraCACandidate struct {
	check ExtraCACheck
	pem   []byte // canonical PEM, what setExtraCA writes
}

// buildExtraCA decides if text can be saved as the extra CA file. The check
// is strict where the loader is tolerant: text that starts a PEM block but is
// not one is refused, not skipped. It writes nothing.
func buildExtraCA(text string) extraCACandidate {
	now := time.Now().UTC()
	refuse := func(code string, certs []ExtraCACertificate) extraCACandidate {
		return extraCACandidate{check: ExtraCACheck{Certificates: certs, Error: code, Now: now}}
	}
	switch {
	case len(text) > extraCAMaxInput:
		return refuse(extraCAErrTooLarge, []ExtraCACertificate{})
	case strings.TrimSpace(text) == "":
		return refuse(extraCAErrEmpty, []ExtraCACertificate{})
	}
	entries, other, malformed := parseExtraCAs([]byte(text))
	if len(entries) > extraCAMaxCerts {
		return refuse(extraCAErrTooMany, []ExtraCACertificate{})
	}
	certs := extraCADetails(entries, extraCAMaxCerts)
	problems := map[extraCAProblem]bool{}
	for _, entry := range entries {
		problems[entry.problem] = true
	}
	switch {
	case other > 0:
		return refuse(extraCAErrOtherBlock, certs)
	case malformed > 0:
		return refuse(extraCAErrMalformed, certs)
	case len(entries) == 0 || problems[extraCAInvalid]:
		return refuse(extraCAErrInvalid, certs)
	case problems[extraCANotCA]:
		return refuse(extraCAErrNotCA, certs)
	case problems[extraCADuplicate]:
		return refuse(extraCAErrDuplicate, certs)
	case problems[extraCABuiltIn]:
		return refuse(extraCAErrBuiltIn, certs)
	}

	var out []byte
	for _, entry := range entries {
		out = append(out, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: entry.cert.Raw})...)
	}
	// The file is what counts: it must fit the loader's limit and give the same certificates back.
	if len(out) > extraCAMaxBytes {
		return refuse(extraCAErrTooLarge, certs)
	}
	back, _, _ := parseExtraCAs(out)
	if len(back) != len(entries) {
		return refuse(extraCAErrInvalid, certs)
	}
	for i, entry := range back {
		if entry.problem != extraCAUsable || extraCAFingerprint(entry.cert) != certs[i].Fingerprint {
			return refuse(extraCAErrInvalid, certs)
		}
	}
	return extraCACandidate{check: ExtraCACheck{Certificates: certs, Now: now}, pem: out}
}

func checkExtraCA(text string) ExtraCACheck {
	return buildExtraCA(text).check
}

func extraCAStateFromFile() ExtraCAState {
	state := ExtraCAState{
		Status:       extraCAStatusAbsent,
		Certificates: []ExtraCACertificate{},
		Path:         extraCAPath,
		Loaded:       len(extraCALoaded),
		Now:          time.Now().UTC(),
	}
	if info, err := os.Lstat(extraCAPath); err == nil {
		state.CanRemove = info.Mode().IsRegular()
	}
	data, reason := readExtraCAFileReason(extraCAPath)
	var fingerprints []string
	switch {
	case reason == extraCAFileAbsent:
	case reason != "":
		state.Status, state.Reason = extraCAStatusUnusable, reason
	default:
		entries, other, malformed := parseExtraCAs(data)
		state.Certificates = extraCADetails(entries, extraCAMaxListed)
		for _, entry := range entries {
			switch {
			case entry.cert == nil:
				state.Unreadable++
			case entry.problem == extraCAUsable:
				fingerprints = append(fingerprints, extraCAFingerprint(entry.cert))
			}
		}
		state.Total = len(entries) - state.Unreadable
		// What the loader ignores without an entry is not a certificate either.
		state.Unreadable += other + malformed
		state.Status = extraCAStatusOK
		if len(fingerprints) == 0 {
			state.Status, state.Reason = extraCAStatusUnusable, extraCAFileNoUsable
		}
	}
	slices.Sort(fingerprints)
	state.RestartNeeded = !slices.Equal(fingerprints, extraCALoaded)
	return state
}

// syncDir flushes the entries of a directory to storage.
func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	if err := d.Sync(); err != nil {
		_ = d.Close()
		return err
	}
	return d.Close()
}

// notDurableError says that a change was made but may not survive a power loss
// or reboot, because flushing the directory failed. The file already has its
// new state, so callers read it again instead of assuming the old one.
type notDurableError struct{ err error }

func (e *notDurableError) Error() string {
	return "the change was made but may not survive a reboot: " + e.err.Error()
}

func (e *notDurableError) Unwrap() error { return e.err }

// writeFileAtomic replaces the regular file at path (or creates it) with data.
// The data goes to a temporary file in the same directory, which is synced and
// then renamed, and the directory is synced, so a failed write leaves the old
// file intact. A symbolic link or other special file at path is refused, not
// followed. A *notDurableError means the file was replaced but the directory
// could not be flushed.
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%s is not a regular file", path)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	dir := filepath.Dir(path)
	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		// Make the new directory and its entry in the parent durable.
		if err := extraCASyncDir(dir); err != nil {
			return err
		}
		if err := extraCASyncDir(filepath.Dir(dir)); err != nil {
			return err
		}
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // fails harmlessly after a successful rename
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	if err := extraCASyncDir(dir); err != nil {
		return &notDurableError{err}
	}
	return nil
}

// removeFileDurably removes the regular file at path, if there is one, and
// flushes the directory. A symbolic link or other special file is refused. An
// absent file still has its directory flushed, so that a removal which could
// not be flushed can be tried again. A missing directory is left alone.
func removeFileDurably(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		if err := extraCASyncDir(filepath.Dir(path)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return &notDurableError{err}
		}
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", path)
	}
	if err := os.Remove(path); err != nil {
		return err
	}
	if err := extraCASyncDir(filepath.Dir(path)); err != nil {
		return &notDurableError{err}
	}
	return nil
}

func logExtraCA(msg string, certs []ExtraCACertificate) {
	// Subjects and fingerprints only, never the certificate text.
	subjects := make([]string, 0, len(certs))
	fingerprints := make([]string, 0, len(certs))
	for _, c := range certs {
		subjects = append(subjects, c.Subject)
		fingerprints = append(fingerprints, c.Fingerprint)
	}
	logger.Info().Strs("subjects", subjects).Strs("sha256", fingerprints).Msg(msg)
}

func rpcCheckExtraCA(pemText string) (ExtraCACheck, error) {
	return checkExtraCA(pemText), nil
}

func rpcGetExtraCA() (ExtraCAState, error) {
	extraCAMu.Lock()
	defer extraCAMu.Unlock()
	return extraCAStateFromFile(), nil
}

// rpcSetExtraCA saves the certificates of pemText as the extra CA file, if
// they are the ones the user was shown: fingerprints are those that
// checkExtraCA returned for this text, in order. Only the certificates are
// written, in canonical PEM, so nothing else that was pasted along with them is
// kept. The running app does not use them until it restarts.
func rpcSetExtraCA(pemText string, fingerprints []string) (ExtraCAState, error) {
	candidate := buildExtraCA(pemText)
	if candidate.check.Error != "" {
		return ExtraCAState{}, fmt.Errorf("the certificates cannot be saved: %s", candidate.check.Error)
	}
	seen := make([]string, 0, len(candidate.check.Certificates))
	for _, c := range candidate.check.Certificates {
		seen = append(seen, c.Fingerprint)
	}
	if !slices.Equal(seen, fingerprints) {
		return ExtraCAState{}, errors.New("the certificates are not the ones that were checked")
	}

	extraCAMu.Lock()
	defer extraCAMu.Unlock()
	if extraCAResetting {
		return ExtraCAState{}, errors.New("the certificates cannot be saved: a factory reset is under way")
	}
	err := writeFileAtomic(extraCAPath, candidate.pem, 0o600)
	var notDurable *notDurableError
	if err != nil && !errors.As(err, &notDurable) {
		return ExtraCAState{}, fmt.Errorf("failed to save the extra CA file: %w", err)
	}
	logExtraCA("saved extra CA certificates", candidate.check.Certificates)
	if notDurable != nil {
		logger.Error().Err(notDurable).Msg("extra CA file saved but not flushed")
		return ExtraCAState{}, notDurable
	}
	return extraCAStateFromFile(), nil
}

func rpcRemoveExtraCA() (ExtraCAState, error) {
	extraCAMu.Lock()
	defer extraCAMu.Unlock()
	before := extraCAStateFromFile()
	err := removeFileDurably(extraCAPath)
	var notDurable *notDurableError
	if err != nil && !errors.As(err, &notDurable) {
		return ExtraCAState{}, fmt.Errorf("failed to remove the extra CA file: %w", err)
	}
	logExtraCA("removed extra CA certificates", before.Certificates)
	if notDurable != nil {
		logger.Error().Err(notDurable).Msg("extra CA file removed but not flushed")
		return ExtraCAState{}, notDurable
	}
	return extraCAStateFromFile(), nil
}
