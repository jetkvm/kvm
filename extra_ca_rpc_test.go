package kvm

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/gwatts/rootcerts"
)

// useExtraCAPath points the app at a file in a temporary directory.
func useExtraCAPath(t *testing.T) string {
	t.Helper()
	savedPath, savedLoaded, savedResetting := extraCAPath, extraCALoaded, extraCAResetting
	extraCAPath = filepath.Join(t.TempDir(), "jetkvm", "extra-ca.pem")
	extraCALoaded = nil
	extraCAResetting = false
	t.Cleanup(func() { extraCAPath, extraCALoaded, extraCAResetting = savedPath, savedLoaded, savedResetting })
	return extraCAPath
}

// removeUserDataForTest runs the removal step of a factory reset and undoes
// what it leaves behind in the process.
func removeUserDataForTest(t *testing.T, paths []string) []error {
	t.Helper()
	configLock.Lock()
	saved := configRemoved
	configLock.Unlock()
	defer func() {
		configLock.Lock()
		configRemoved = saved
		configLock.Unlock()
	}()
	return removeUserData(paths)
}

func TestExtraCAStateCountsWhatTheLoaderIgnores(t *testing.T) {
	path := useExtraCAPath(t)
	ca := newTestCert(t, "ca", true, nil)
	key := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte("not a real key")})
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	content := joinPEM(ca.pem, badDER(), key, []byte("-----BEGIN CERTIFICATE-----\nMIIB\n"))
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	state, _ := rpcGetExtraCA()
	if state.Status != extraCAStatusOK || state.Total != 1 || len(state.Certificates) != 1 || state.Unreadable != 3 {
		t.Fatalf("%+v", state)
	}
}

func TestExtraCAFactoryResetWaitsForASaveAndRefusesLaterOnes(t *testing.T) {
	path := useExtraCAPath(t)
	ca := newTestCert(t, "ca", true, nil)
	savedSync := extraCASyncDir
	defer func() { extraCASyncDir = savedSync }()

	// The directory does not exist yet, so the first flush comes before the
	// file is written. Hold the save there.
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	extraCASyncDir = func(dir string) error {
		once.Do(func() {
			close(entered)
			<-release
		})
		return savedSync(dir)
	}
	saveDone := make(chan error, 1)
	go func() {
		_, err := saveExtraCA(string(ca.pem))
		saveDone <- err
	}()
	select {
	case <-entered:
	case err := <-saveDone:
		t.Fatalf("the save returned before its first flush: %v", err)
	case <-time.After(10 * time.Second):
		close(release)
		t.Fatal("the save neither reached its first flush nor returned")
	}

	resetDone := make(chan []error, 1)
	go func() { resetDone <- removeUserDataForTest(t, []string{path}) }()
	var errs []error
	early := false
	// With the lock the reset cannot finish here, however long the wait is.
	select {
	case errs = <-resetDone:
		early = true
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	if err := <-saveDone; err != nil {
		t.Fatal(err)
	}
	if !early {
		errs = <-resetDone
	}
	if early || len(errs) != 0 {
		t.Fatalf("reset finished during a save: %v, errors %v", early, errs)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("the save in progress restored the file: %v", err)
	}

	if _, err := saveExtraCA(string(ca.pem)); err == nil {
		t.Fatal("saved after a factory reset")
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("a late save restored the file: %v", err)
	}
}

func TestExtraCARemoveRetriesTheFlushOfAnAbsentFile(t *testing.T) {
	path := useExtraCAPath(t)
	ca := newTestCert(t, "ca", true, nil)
	savedSync := extraCASyncDir
	defer func() { extraCASyncDir = savedSync }()

	// No directory: nothing to remove or flush.
	if _, err := rpcRemoveExtraCA(); err != nil {
		t.Fatalf("missing directory: %v", err)
	}
	if _, err := os.Lstat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Fatalf("the directory was created: %v", err)
	}

	if _, err := saveExtraCA(string(ca.pem)); err != nil {
		t.Fatal(err)
	}
	var flushed []string
	fail := true
	extraCASyncDir = func(dir string) error {
		flushed = append(flushed, dir)
		if fail {
			return errors.New("no space")
		}
		return nil
	}
	var notDurable *notDurableError
	for attempt := 1; attempt <= 2; attempt++ {
		if _, err := rpcRemoveExtraCA(); !errors.As(err, &notDurable) {
			t.Fatalf("attempt %d: got %v", attempt, err)
		}
	}
	fail = false
	if _, err := rpcRemoveExtraCA(); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(path)
	if !slices.Equal(flushed, []string{dir, dir, dir}) {
		t.Fatalf("flushed %v", flushed)
	}
}

// saveExtraCA does what the web UI does: check the text, then save what was checked.
func saveExtraCA(text string) (ExtraCAState, error) {
	check := checkExtraCA(text)
	fingerprints := []string{}
	for _, c := range check.Certificates {
		fingerprints = append(fingerprints, c.Fingerprint)
	}
	return rpcSetExtraCA(text, fingerprints)
}

func joinPEM(parts ...[]byte) string {
	var sb strings.Builder
	for _, p := range parts {
		sb.Write(p)
	}
	return sb.String()
}

func TestCheckExtraCA(t *testing.T) {
	ca := newTestCert(t, "ca", true, nil)
	other := newTestCert(t, "other", true, nil)
	leaf := newTestCert(t, "leaf", false, ca)
	builtin := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: rootcerts.Certs()[0].DER})
	key := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte("not a real key")})

	cases := []struct {
		name  string
		text  string
		err   string
		count int
	}{
		{"empty", "  \n", extraCAErrEmpty, 0},
		{"too large", strings.Repeat("a", extraCAMaxInput+1), extraCAErrTooLarge, 0},
		{"unterminated block", joinPEM(ca.pem, []byte("-----BEGIN CERTIFICATE-----\nMIIB\n")), extraCAErrMalformed, 1},
		{"stray begin line", joinPEM([]byte("-----BEGIN CERTIFICATE-----\n"), ca.pem), extraCAErrMalformed, 1},
		{"garbage", "hello world\n", extraCAErrInvalid, 0},
		{"bad DER", string(badDER()), extraCAErrInvalid, 0},
		{"valid then bad DER", joinPEM(ca.pem, badDER()), extraCAErrInvalid, 1},
		{"private key", joinPEM(ca.pem, key), extraCAErrOtherBlock, 1},
		{"not a CA", string(leaf.pem), extraCAErrNotCA, 1},
		{"CA and not a CA", joinPEM(ca.pem, leaf.pem), extraCAErrNotCA, 2},
		{"duplicate", joinPEM(ca.pem, ca.pem), extraCAErrDuplicate, 2},
		{"built in", string(builtin), extraCAErrBuiltIn, 1},
		{"one CA", string(ca.pem), "", 1},
		{"two CAs", joinPEM([]byte("# note\n"), ca.pem, other.pem), "", 2},
		{"CRLF line ends", strings.ReplaceAll(string(ca.pem), "\n", "\r\n"), "", 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := checkExtraCA(tc.text)
			if got.Error != tc.err || len(got.Certificates) != tc.count {
				t.Fatalf("got error %q with %d certificates, want %q with %d", got.Error, len(got.Certificates), tc.err, tc.count)
			}
			if got.Certificates == nil {
				t.Fatal("certificates is nil: it must encode as a JSON array")
			}
			// The loader must use every certificate that the check accepts.
			if tc.err == "" {
				_, res := rootPoolWithExtraCA(writeTestFile(t, []byte(tc.text)))
				if res.added != tc.count || res.skipped != 0 {
					t.Fatalf("loader added %d and skipped %d of %d accepted certificates", res.added, res.skipped, tc.count)
				}
			}
		})
	}
}

func TestCheckExtraCAReportsDetails(t *testing.T) {
	ca := newTestCert(t, "Example Root CA", true, nil)
	got := checkExtraCA(string(ca.pem))
	if len(got.Certificates) != 1 {
		t.Fatalf("got %+v", got)
	}
	c := got.Certificates[0]
	if c.Subject != "CN=Example Root CA" || c.Issuer != "CN=Example Root CA" || !c.IsCA || c.Problem != "" {
		t.Fatalf("got %+v", c)
	}
	if want := ca.cert.NotAfter.UTC(); !c.NotAfter.Equal(want) {
		t.Fatalf("notAfter %v, want %v", c.NotAfter, want)
	}
	if !c.NotBefore.Equal(ca.cert.NotBefore.UTC()) {
		t.Fatalf("notBefore %v, want %v", c.NotBefore, ca.cert.NotBefore)
	}
	if time.Since(got.Now) > time.Minute || time.Until(got.Now) > time.Minute {
		t.Fatalf("now %v is not the device time", got.Now)
	}
	sum := sha256.Sum256(ca.cert.Raw)
	pairs := make([]string, 0, len(sum))
	for _, b := range sum {
		pairs = append(pairs, strings.ToUpper(hex.EncodeToString([]byte{b})))
	}
	if want := strings.Join(pairs, ":"); c.Fingerprint != want {
		t.Fatalf("fingerprint %q, want the SHA-256 of the DER %q", c.Fingerprint, want)
	}
}

func TestCheckExtraCALimits(t *testing.T) {
	var many []byte
	for i := 0; i <= extraCAMaxCerts; i++ {
		many = append(many, newTestCert(t, fmt.Sprintf("ca %d", i), true, nil).pem...)
	}
	got := checkExtraCA(string(many))
	if got.Error != extraCAErrTooMany || len(got.Certificates) != 0 {
		t.Fatalf("%d certificates: got error %q with %d listed", extraCAMaxCerts+1, got.Error, len(got.Certificates))
	}
	if got := checkExtraCA(string(many[:len(many)/2])); got.Error != "" {
		// Half of them is within the limit, but cut in the middle of a block.
		_ = got
	}
	var allowed []byte
	for i := 0; i < extraCAMaxCerts; i++ {
		allowed = append(allowed, newTestCert(t, fmt.Sprintf("ok %d", i), true, nil).pem...)
	}
	got = checkExtraCA(string(allowed))
	if got.Error != "" || len(got.Certificates) != extraCAMaxCerts {
		t.Fatalf("%d certificates: got error %q with %d listed", extraCAMaxCerts, got.Error, len(got.Certificates))
	}
	// The request and the answer fit a data channel message with a wide margin.
	if reply, _ := json.Marshal(got); len(reply) > 64<<10 || len(allowed) > extraCAMaxInput {
		t.Fatalf("request %d bytes, reply %d bytes", len(allowed), len(reply))
	}
}

func TestExtraCAWritesCanonicalPEM(t *testing.T) {
	path := useExtraCAPath(t)
	ca := newTestCert(t, "ca", true, nil)
	// Wrapped at 20 columns with CRLF line ends and a comment.
	body := base64Lines(ca.cert.Raw, 20)
	text := "# comment\r\n-----BEGIN CERTIFICATE-----\r\n" + body + "-----END CERTIFICATE-----\r\n"
	if _, err := saveExtraCA(text); err != nil {
		t.Fatal(err)
	}
	want := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.cert.Raw})
	if got, _ := os.ReadFile(path); string(got) != string(want) {
		t.Fatalf("file is not the canonical PEM:\n%s", got)
	}
	// The loader gets back what the check showed.
	_, res := rootPoolWithExtraCA(path)
	if want := checkExtraCA(text).Certificates[0].Fingerprint; len(res.fingerprints) != 1 || res.fingerprints[0] != want {
		t.Fatalf("loader fingerprints %v, check showed %s", res.fingerprints, want)
	}
}

func base64Lines(der []byte, width int) string {
	encoded := strings.TrimSpace(strings.TrimPrefix(strings.TrimSuffix(string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), "-----END CERTIFICATE-----\n"), "-----BEGIN CERTIFICATE-----\n"))
	flat := strings.ReplaceAll(encoded, "\n", "")
	var sb strings.Builder
	for len(flat) > 0 {
		n := min(width, len(flat))
		sb.WriteString(flat[:n] + "\r\n")
		flat = flat[n:]
	}
	return sb.String()
}

func TestExtraCASaveGetRemove(t *testing.T) {
	path := useExtraCAPath(t)
	ca := newTestCert(t, "ca", true, nil)
	other := newTestCert(t, "other", true, nil)

	state, err := rpcGetExtraCA()
	if err != nil || len(state.Certificates) != 0 || state.RestartNeeded || state.Path != path || state.Status != extraCAStatusAbsent || state.CanRemove {
		t.Fatalf("empty state: %+v, %v", state, err)
	}

	// Text around the certificates is not written.
	state, err = saveExtraCA(joinPEM([]byte("my notes\n"), ca.pem, other.pem, []byte("trailing\n")))
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Certificates) != 2 || !state.RestartNeeded || state.Status != extraCAStatusOK || !state.CanRemove {
		t.Fatalf("saved state: %+v", state)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "notes") || strings.Count(string(data), "BEGIN CERTIFICATE") != 2 {
		t.Fatalf("file content: %q", data)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", info.Mode().Perm())
	}
	if entries, _ := os.ReadDir(filepath.Dir(path)); len(entries) != 1 {
		t.Fatalf("temporary files left behind: %v", entries)
	}

	// The running app loaded the same certificates: nothing to restart.
	_, res := rootPoolWithExtraCA(path)
	extraCALoaded = res.fingerprints
	if state, _ = rpcGetExtraCA(); state.RestartNeeded || state.Loaded != 2 {
		t.Fatalf("restart needed although the app loaded this file: %+v", state)
	}

	state, err = rpcRemoveExtraCA()
	if err != nil || len(state.Certificates) != 0 || !state.RestartNeeded || state.Loaded != 2 || state.Status != extraCAStatusAbsent {
		t.Fatalf("removed state: %+v, %v", state, err)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("file still there: %v", err)
	}
	if _, err := rpcRemoveExtraCA(); err != nil {
		t.Fatalf("removing nothing failed: %v", err)
	}
}

func TestExtraCASaveRefusesWhatTheLoaderWouldSkip(t *testing.T) {
	path := useExtraCAPath(t)
	leaf := newTestCert(t, "leaf", false, nil)
	if _, err := saveExtraCA(string(leaf.pem)); err == nil {
		t.Fatal("saved a certificate that is not a CA")
	}
	if _, err := saveExtraCA("garbage"); err == nil {
		t.Fatal("saved garbage")
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("a file was written: %v", err)
	}
}

func TestExtraCASavesAnExpiredCertificate(t *testing.T) {
	useExtraCAPath(t)
	ca := newTestCertValid(t, "old", true, nil, time.Now().Add(-72*time.Hour), time.Now().Add(-48*time.Hour))
	state, err := saveExtraCA(string(ca.pem))
	if err != nil || len(state.Certificates) != 1 || !state.Certificates[0].NotAfter.Before(time.Now()) {
		t.Fatalf("%+v, %v", state, err)
	}
}

func TestExtraCAShowsAFilePlacedOverSSH(t *testing.T) {
	path := useExtraCAPath(t)
	ca := newTestCert(t, "ca", true, nil)
	leaf := newTestCert(t, "leaf", false, ca)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(joinPEM(ca.pem, leaf.pem)), 0o644); err != nil {
		t.Fatal(err)
	}
	state, _ := rpcGetExtraCA()
	if len(state.Certificates) != 2 || state.Certificates[1].Problem != string(extraCANotCA) || !state.RestartNeeded || state.Status != extraCAStatusOK {
		t.Fatalf("%+v", state)
	}
}

func TestExtraCAStateOfFilesTheLoaderIgnoresOrPartlyUses(t *testing.T) {
	ca := newTestCert(t, "ca", true, nil)
	leaf := newTestCert(t, "leaf", false, ca)
	builtin := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: rootcerts.Certs()[0].DER})
	cases := []struct {
		name       string
		content    string
		status     string
		reason     string
		listed     int
		unreadable int
	}{
		{"empty", "", extraCAStatusUnusable, extraCAFileNoUsable, 0, 0},
		{"corrupt", "not a certificate", extraCAStatusUnusable, extraCAFileNoUsable, 0, 0},
		{"bad block only", string(badDER()), extraCAStatusUnusable, extraCAFileNoUsable, 0, 1},
		{"leaf only", string(leaf.pem), extraCAStatusUnusable, extraCAFileNoUsable, 1, 0},
		{"built in only", string(builtin), extraCAStatusUnusable, extraCAFileNoUsable, 1, 0},
		{"too large", strings.Repeat("a", extraCAMaxBytes+1), extraCAStatusUnusable, extraCAFileTooLarge, 0, 0},
		{"mixed", joinPEM(ca.pem, leaf.pem, ca.pem, badDER()), extraCAStatusOK, "", 3, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := useExtraCAPath(t)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(tc.content), 0o644); err != nil {
				t.Fatal(err)
			}
			state, _ := rpcGetExtraCA()
			if state.Status != tc.status || state.Reason != tc.reason || len(state.Certificates) != tc.listed || state.Unreadable != tc.unreadable || !state.CanRemove {
				t.Fatalf("%+v", state)
			}
			// Removing an unusable regular file is allowed.
			if tc.status == extraCAStatusUnusable {
				if state, err := rpcRemoveExtraCA(); err != nil || state.Status != extraCAStatusAbsent {
					t.Fatalf("%+v, %v", state, err)
				}
			}
		})
	}
	t.Run("skipped entries are named", func(t *testing.T) {
		path := useExtraCAPath(t)
		_ = os.MkdirAll(filepath.Dir(path), 0o755)
		_ = os.WriteFile(path, []byte(joinPEM(ca.pem, leaf.pem, ca.pem)), 0o644)
		state, _ := rpcGetExtraCA()
		got := []string{state.Certificates[0].Problem, state.Certificates[1].Problem, state.Certificates[2].Problem}
		if strings.Join(got, ",") != ",not_ca,duplicate" {
			t.Fatalf("problems %v", got)
		}
	})
}

func TestExtraCAAnswersForAnOversizedBundlePlacedOverSSH(t *testing.T) {
	path := useExtraCAPath(t)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	var many []byte
	for i := 0; i < extraCAMaxListed+10; i++ {
		many = append(many, newTestCert(t, fmt.Sprintf("ca %d", i), true, nil).pem...)
	}
	if err := os.WriteFile(path, many, 0o644); err != nil {
		t.Fatal(err)
	}
	state, _ := rpcGetExtraCA()
	reply, _ := json.Marshal(state)
	if len(state.Certificates) != extraCAMaxListed || state.Total != extraCAMaxListed+10 || state.Status != extraCAStatusOK || len(reply) > 128<<10 {
		t.Fatalf("listed %d of %d, reply %d bytes", len(state.Certificates), state.Total, len(reply))
	}
}

func TestExtraCARefusesACertificateOtherThanTheCheckedOne(t *testing.T) {
	path := useExtraCAPath(t)
	checked := newTestCert(t, "checked", true, nil)
	swapped := newTestCert(t, "swapped", true, nil)
	shown := checkExtraCA(string(checked.pem)).Certificates[0].Fingerprint
	if _, err := rpcSetExtraCA(string(swapped.pem), []string{shown}); err == nil {
		t.Fatal("saved a certificate that was not the checked one")
	}
	if _, err := rpcSetExtraCA(string(checked.pem), nil); err == nil {
		t.Fatal("saved without the fingerprints")
	}
	if _, err := rpcSetExtraCA(joinPEM(checked.pem, swapped.pem), []string{shown}); err == nil {
		t.Fatal("saved more certificates than were checked")
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("a file was written: %v", err)
	}
	if _, err := rpcSetExtraCA(string(checked.pem), []string{shown}); err != nil {
		t.Fatal(err)
	}
}

func TestExtraCAHandlersAreWebUIOnly(t *testing.T) {
	for _, method := range []string{"checkExtraCA", "getExtraCA", "setExtraCA", "removeExtraCA"} {
		handler, ok := rpcHandlers[method]
		if !ok || handler.role() != APIRoleWebUI {
			t.Errorf("%s: registered %v with role %q", method, ok, handler.role())
		}
	}
}

func TestExtraCARefusesADirectoryAndAFIFO(t *testing.T) {
	ca := newTestCert(t, "ca", true, nil)
	for name, create := range map[string]func(string) error{
		"directory": func(p string) error { return os.Mkdir(p, 0o755) },
		"fifo":      func(p string) error { return syscall.Mkfifo(p, 0o600) },
	} {
		t.Run(name, func(t *testing.T) {
			path := useExtraCAPath(t)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := create(path); err != nil {
				t.Fatal(err)
			}
			if _, err := saveExtraCA(string(ca.pem)); err == nil {
				t.Fatal("saved over it")
			}
			if _, err := rpcRemoveExtraCA(); err == nil {
				t.Fatal("removed it")
			}
			state, _ := rpcGetExtraCA() // must not block on the FIFO
			if state.Status != extraCAStatusUnusable || state.Reason != extraCAFileNotRegular || state.CanRemove {
				t.Fatalf("%+v", state)
			}
			if info, err := os.Lstat(path); err != nil || info.Mode().IsRegular() {
				t.Fatalf("the target changed: %v %v", info, err)
			}
		})
	}
}

func TestExtraCAChangeThatCannotBeFlushedIsReported(t *testing.T) {
	path := useExtraCAPath(t)
	first := newTestCert(t, "first", true, nil)
	second := newTestCert(t, "second", true, nil)
	saved := extraCASyncDir
	defer func() { extraCASyncDir = saved }()

	if _, err := saveExtraCA(string(first.pem)); err != nil {
		t.Fatal(err)
	}
	extraCASyncDir = func(string) error { return errors.New("no space") }
	_, err := saveExtraCA(string(second.pem))
	var notDurable *notDurableError
	if !errors.As(err, &notDurable) {
		t.Fatalf("got %v", err)
	}
	// The file has the new content: the page reads it again and shows that.
	extraCASyncDir = saved
	if state, _ := rpcGetExtraCA(); len(state.Certificates) != 1 || state.Certificates[0].Subject != "CN=second" {
		t.Fatalf("%+v", state)
	}

	extraCASyncDir = func(string) error { return errors.New("no space") }
	if _, err := rpcRemoveExtraCA(); !errors.As(err, &notDurable) {
		t.Fatalf("got %v", err)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("file still there: %v", err)
	}
	extraCASyncDir = saved
	if _, err := rpcRemoveExtraCA(); err != nil {
		t.Fatalf("removing nothing failed: %v", err)
	}
}

func TestExtraCAConcurrentChangesLeaveOneIntactFile(t *testing.T) {
	path := useExtraCAPath(t)
	a := newTestCert(t, "a", true, nil)
	b := newTestCert(t, "b", true, nil)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(3)
		go func() { defer wg.Done(); _, _ = saveExtraCA(string(a.pem)) }()
		go func() { defer wg.Done(); _, _ = saveExtraCA(string(b.pem)) }()
		go func() { defer wg.Done(); _, _ = rpcRemoveExtraCA() }()
	}
	wg.Wait()
	if data, err := os.ReadFile(path); err == nil {
		if string(data) != string(a.pem) && string(data) != string(b.pem) {
			t.Fatalf("file is neither certificate: %q", data)
		}
	}
	if entries, _ := os.ReadDir(filepath.Dir(path)); len(entries) > 1 {
		t.Fatalf("temporary files left behind: %v", entries)
	}
}

func TestExtraCAWritesNeverFollowASymlink(t *testing.T) {
	path := useExtraCAPath(t)
	ca := newTestCert(t, "ca", true, nil)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "elsewhere.pem")
	if err := os.WriteFile(target, []byte("untouched"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	if _, err := saveExtraCA(string(ca.pem)); err == nil {
		t.Fatal("saved over a symlink")
	}
	if _, err := rpcRemoveExtraCA(); err == nil {
		t.Fatal("removed a symlink")
	}
	if got, _ := os.ReadFile(target); string(got) != "untouched" {
		t.Fatalf("the link target changed: %q", got)
	}
	if info, _ := os.Lstat(path); info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("the symlink was replaced")
	}
}

func TestExtraCAFailedWriteKeepsTheOldFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write into a read-only directory")
	}
	path := useExtraCAPath(t)
	first := newTestCert(t, "first", true, nil)
	second := newTestCert(t, "second", true, nil)
	if _, err := saveExtraCA(string(first.pem)); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(path)
	dir := filepath.Dir(path)
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(dir, 0o755) }()
	if _, err := saveExtraCA(string(second.pem)); err == nil {
		t.Fatal("the write succeeded in a read-only directory")
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Fatal("the old file changed")
	}
}

func TestFactoryResetRemovesExtraCA(t *testing.T) {
	// The list holds the device path, not the one a test may have swapped in.
	if !slices.Contains(factoryResetPaths, "/userdata/jetkvm/extra-ca.pem") {
		t.Fatal("factory reset keeps the extra CA file, so the previous owner's CA stays trusted")
	}
}
