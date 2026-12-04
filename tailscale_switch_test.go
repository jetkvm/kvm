package kvm

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tailscale/wireguard-go/tun/tuntest"

	"github.com/jetkvm/kvm/internal/tailscale"
	"tailscale.com/ipn"
	"tailscale.com/ipn/store"
	"tailscale.com/net/netns"
	"tailscale.com/tstest/integration"
	"tailscale.com/tstest/integration/testcontrol"
	tslogger "tailscale.com/types/logger"
)

var scriptTailscaleReleases = []struct {
	version string
	sha256  map[string]string
}{
	{
		version: "1.86.2",
		sha256: map[string]string{
			"amd64": "3b122d9f1fbf281cf3c79fd61e84c89af9a3647c464859cbee8f133ffa74e8f8",
			"arm64": "bcc23dc30be2309c09f0d70692abf7442bc4772b491989b175734f0ca8a5fb9f",
		},
	},
	{
		version: "1.106.4",
		sha256: map[string]string{
			"amd64": "b2ed0c7b6109669d690ceef57e9112a0fc24f45c5cafacdc2ae999a91d1050f1",
			"arm64": "60f9338104b1fef6cb1a9bfc2343ada46af245f31ec725851df267b8fa4d987d",
		},
	},
}

func TestSwitchToBuiltinTakesOverScriptInstall(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the script installation runs the Linux tailscaled")
	}
	for _, release := range scriptTailscaleReleases {
		t.Run(release.version, func(t *testing.T) {
			sum, ok := release.sha256[runtime.GOARCH]
			if !ok {
				t.Skipf("no Tailscale %s release for %s", release.version, runtime.GOARCH)
			}
			archive := fetchTailscaleRelease(t, release.version, sum)
			control := startSwitchTestControl(t)
			script := installScriptTailscale(t, archive)
			useBuiltinTailscaleForTest(t)

			daemon, socket := runScriptTailscaled(t, script)
			loginScriptTailscale(t, script, socket, control)
			before := scriptTailscaleIPs(t, script, socket)

			require.NoError(t, rpcSwitchTailscaleToBuiltin())

			select {
			case <-daemon:
			case <-time.After(10 * time.Second):
				t.Fatal("the script tailscaled is still running")
			}
			assert.NoDirExists(t, script.Dir)
			assert.NoDirExists(t, script.Dir+".removed")
			for _, initScript := range script.InitScripts {
				assert.NoFileExists(t, initScript)
			}
			_, err := os.Lstat(script.CLILink)
			assert.ErrorIs(t, err, os.ErrNotExist)

			saved := loadSavedConfig(t)
			assert.True(t, saved.TailscaleEnabled)
			assert.Equal(t, control.HTTPTestServer.URL, saved.TailscaleControlURL)

			status := waitForBuiltinRunning(t)
			assert.ElementsMatch(t, before, status.Self.TailscaleIPs)
			assert.Len(t, control.AllNodes(), 1)
		})
	}
}

func fetchTailscaleRelease(t *testing.T, version, sum string) string {
	t.Helper()
	cache, err := os.UserCacheDir()
	require.NoError(t, err)
	name := fmt.Sprintf("tailscale_%s_%s.tgz", version, runtime.GOARCH)
	path := filepath.Join(cache, "jetkvm-tests", name)
	if fileSHA256(path) == sum {
		return path
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://pkgs.tailscale.com/stable/"+name, nil)
	require.NoError(t, err)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode, "download %s", name)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	f, err := os.CreateTemp(filepath.Dir(path), name+".*.tmp")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.Remove(f.Name()) })
	_, err = io.Copy(f, resp.Body)
	require.NoError(t, errors.Join(err, f.Close()))
	require.Equal(t, sum, fileSHA256(f.Name()), "checksum of %s", name)
	require.NoError(t, os.Rename(f.Name(), path))
	return path
}

func fileSHA256(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}

func installScriptTailscale(t *testing.T, archive string) tailscale.ScriptInstall {
	t.Helper()
	root := t.TempDir()
	script := tailscale.ScriptInstall{
		Dir: filepath.Join(root, "tailscale"),
		InitScripts: []string{
			filepath.Join(root, "userdata", "init.d", "S22tailscale"),
			filepath.Join(root, "etc", "init.d", "S22tailscale"),
		},
		CLILink: filepath.Join(root, "bin", "tailscale"),
	}
	require.NoError(t, os.MkdirAll(filepath.Join(script.Dir, "var"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Dir(script.CLILink), 0o755))
	extractTailscaleBinaries(t, archive, script.Dir)
	for _, initScript := range script.InitScripts {
		require.NoError(t, os.MkdirAll(filepath.Dir(initScript), 0o755))
		require.NoError(t, os.WriteFile(initScript, []byte("#!/bin/sh\n"), 0o755))
	}
	require.NoError(t, os.Symlink(filepath.Join(script.Dir, "tailscale"), script.CLILink))

	previous := tailscale.DefaultScriptInstall
	tailscale.DefaultScriptInstall = script
	t.Cleanup(func() { tailscale.DefaultScriptInstall = previous })
	return script
}

func extractTailscaleBinaries(t *testing.T, archive, dir string) {
	t.Helper()
	f, err := os.Open(archive)
	require.NoError(t, err)
	defer f.Close()
	gz, err := gzip.NewReader(f)
	require.NoError(t, err)
	tr := tar.NewReader(gz)
	found := 0
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		require.NoError(t, err)
		name := filepath.Base(hdr.Name)
		if hdr.Typeflag != tar.TypeReg || (name != "tailscale" && name != "tailscaled") {
			continue
		}
		out, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		require.NoError(t, err)
		_, err = io.Copy(out, tr)
		require.NoError(t, errors.Join(err, out.Close()))
		found++
	}
	require.Equal(t, 2, found, "tailscale and tailscaled in %s", archive)
}

func startSwitchTestControl(t *testing.T) *testcontrol.Server {
	t.Helper()
	netns.SetEnabled(false)
	t.Cleanup(func() { netns.SetEnabled(true) })

	control := &testcontrol.Server{
		DERPMap:     integration.RunDERPAndSTUN(t, tslogger.Discard, "127.0.0.1"),
		RequireAuth: true,
		Logf:        tslogger.Discard,
	}
	control.HTTPTestServer = httptest.NewUnstartedServer(control)
	control.HTTPTestServer.Start()
	t.Cleanup(control.HTTPTestServer.Close)
	return control
}

func useBuiltinTailscaleForTest(t *testing.T) {
	t.Helper()
	configDir, stateDir := t.TempDir(), t.TempDir()
	previousConfig, previousPath := config, configPath
	previousStatePath, previousOpenLink := tailscaleStatePath, tailscaleOpenLink
	t.Cleanup(func() {
		tailscaleMu.Lock()
		stopTailscaleLocked()
		tailscaleStartErr = nil
		tailscaleMu.Unlock()
		config, configPath = previousConfig, previousPath
		tailscaleStatePath, tailscaleOpenLink = previousStatePath, previousOpenLink
	})

	defaults := getDefaultConfig()
	config = &defaults
	configPath = filepath.Join(configDir, "kvm_config.json")
	tailscaleStatePath = filepath.Join(stateDir, "tailscale")
	tailscaleOpenLink = func() (*tailscale.Link, error) {
		return &tailscale.Link{
			Device:   tuntest.NewChannelTUN().TUN(),
			SetAddrs: func([]netip.Addr) error { return nil },
		}, nil
	}
}

func runScriptTailscaled(t *testing.T, script tailscale.ScriptInstall) (<-chan struct{}, string) {
	t.Helper()
	socketDir, err := os.MkdirTemp("", "ts")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(socketDir) })
	socket := filepath.Join(socketDir, "tailscaled.sock")

	cmd := exec.Command(filepath.Join(script.Dir, "tailscaled"),
		"--tun=userspace-networking",
		"--statedir="+filepath.Join(script.Dir, "var"),
		"--socket="+socket,
		"--port=0",
		"--no-logs-no-support",
	)
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	require.NoError(t, cmd.Start())
	exited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(exited)
	}()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		<-exited
	})
	require.Eventually(t, func() bool {
		_, err := os.Stat(socket)
		return err == nil
	}, 30*time.Second, 50*time.Millisecond, "tailscaled socket")
	return exited, socket
}

var authURLPattern = regexp.MustCompile(`https?://\S+`)

func loginScriptTailscale(t *testing.T, script tailscale.ScriptInstall, socket string, control *testcontrol.Server) {
	t.Helper()
	controlURL := control.HTTPTestServer.URL
	cmd := exec.Command(filepath.Join(script.Dir, "tailscale"), "--socket="+socket,
		"up", "--login-server="+controlURL, "--hostname=script-install", "--timeout=60s")
	stderr, err := cmd.StderrPipe()
	require.NoError(t, err)
	cmd.Stdout = io.Discard
	require.NoError(t, cmd.Start())

	var output strings.Builder
	approved := false
	scanner := bufio.NewScanner(stderr)
	for scanner.Scan() {
		line := scanner.Text()
		output.WriteString(line + "\n")
		url := authURLPattern.FindString(line)
		if !approved && strings.HasPrefix(url, controlURL) {
			require.True(t, control.CompleteAuth(url), "control did not issue %s", url)
			approved = true
		}
	}
	require.NoError(t, cmd.Wait(), output.String())
	require.True(t, approved, "no login URL from tailscale up:\n%s", output.String())
}

func runScriptCLI(t *testing.T, script tailscale.ScriptInstall, socket string, args ...string) []byte {
	t.Helper()
	out, err := exec.Command(filepath.Join(script.Dir, "tailscale"), append([]string{"--socket=" + socket}, args...)...).CombinedOutput()
	require.NoError(t, err, string(out))
	return out
}

func scriptTailscaleIPs(t *testing.T, script tailscale.ScriptInstall, socket string) []string {
	t.Helper()
	var status struct {
		BackendState string
		Self         struct{ TailscaleIPs []string }
	}
	require.NoError(t, json.Unmarshal(runScriptCLI(t, script, socket, "status", "--json"), &status))
	require.Equal(t, "Running", status.BackendState)
	require.NotEmpty(t, status.Self.TailscaleIPs)
	return status.Self.TailscaleIPs
}

func loadSavedConfig(t *testing.T) Config {
	t.Helper()
	data, err := os.ReadFile(configPath)
	require.NoError(t, err)
	var saved Config
	require.NoError(t, json.Unmarshal(data, &saved))
	return saved
}

func waitForBuiltinRunning(t *testing.T) *tailscale.Status {
	t.Helper()
	var status *tailscale.Status
	require.Eventually(t, func() bool {
		tailscaleMu.Lock()
		defer tailscaleMu.Unlock()
		if tailscaleNode == nil {
			return false
		}
		status = tailscaleNode.Status()
		return status.Running && status.Self != nil && len(status.Self.TailscaleIPs) > 0
	}, 30*time.Second, 50*time.Millisecond, "the built-in client to connect without a login")
	return status
}

func fakeScriptInstall(t *testing.T, controlURL string) (tailscale.ScriptInstall, string) {
	t.Helper()
	root := t.TempDir()
	script := tailscale.ScriptInstall{
		Dir: filepath.Join(root, "tailscale"),
		InitScripts: []string{
			filepath.Join(root, "userdata", "init.d", "S22tailscale"),
			filepath.Join(root, "etc", "init.d", "S22tailscale"),
		},
		CLILink: filepath.Join(root, "bin", "tailscale"),
	}
	marker := filepath.Join(t.TempDir(), "started")
	require.NoError(t, os.MkdirAll(filepath.Join(script.Dir, "var"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Dir(script.CLILink), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(script.Dir, "tailscale"), []byte("cli"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(script.Dir, "tailscaled"), []byte("#!/bin/sh\necho started >> "+marker+"\n"), 0o755))
	for _, initScript := range script.InitScripts {
		require.NoError(t, os.MkdirAll(filepath.Dir(initScript), 0o755))
		require.NoError(t, os.WriteFile(initScript, []byte("#!/bin/sh\n"), 0o755))
	}
	require.NoError(t, os.Symlink(filepath.Join(script.Dir, "tailscale"), script.CLILink))
	st, err := store.New(tslogger.Discard, filepath.Join(script.Dir, "var", "tailscaled.state"))
	require.NoError(t, err)
	require.NoError(t, st.WriteState(ipn.CurrentProfileStateKey, []byte("profile-1")))
	require.NoError(t, st.WriteState("profile-1", []byte(`{"ControlURL":"`+controlURL+`"}`)))

	previous := tailscale.DefaultScriptInstall
	tailscale.DefaultScriptInstall = script
	t.Cleanup(func() { tailscale.DefaultScriptInstall = previous })
	return script, marker
}

func TestSwitchToBuiltinRestoresScriptInstallWhenItFails(t *testing.T) {
	tests := []struct {
		name        string
		breakSwitch func(t *testing.T)
	}{
		{
			name: "state cannot be copied",
			breakSwitch: func(t *testing.T) {
				blocker := filepath.Join(t.TempDir(), "file")
				require.NoError(t, os.WriteFile(blocker, nil, 0o600))
				tailscaleStatePath = filepath.Join(blocker, "tailscale")
			},
		},
		{
			name: "built-in client cannot start",
			breakSwitch: func(t *testing.T) {
				tailscaleOpenLink = func() (*tailscale.Link, error) {
					return nil, errors.New("no tunnel device")
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			useBuiltinTailscaleForTest(t)
			config.TailscaleControlURL = "http://old.example.com"
			require.NoError(t, SaveConfig())
			script, marker := fakeScriptInstall(t, "http://headscale.example.com")
			tt.breakSwitch(t)

			require.Error(t, rpcSwitchTailscaleToBuiltin())

			saved := loadSavedConfig(t)
			assert.False(t, saved.TailscaleEnabled)
			assert.Equal(t, "http://old.example.com", saved.TailscaleControlURL)
			assert.False(t, config.TailscaleEnabled)
			assert.Equal(t, "http://old.example.com", config.TailscaleControlURL)
			assert.Nil(t, tailscaleNode)
			assert.NoError(t, tailscaleStartErr)
			assert.True(t, script.Installed())
			assert.FileExists(t, filepath.Join(script.Dir, "var", "tailscaled.state"))
			for _, initScript := range script.InitScripts {
				assert.FileExists(t, initScript)
			}
			assert.Eventually(t, func() bool {
				_, err := os.Stat(marker)
				return err == nil
			}, 5*time.Second, 10*time.Millisecond, "the script tailscaled was not started again")
		})
	}
}

func TestSwitchToBuiltinRefusesWithoutUsableInstall(t *testing.T) {
	tests := []struct {
		name    string
		prepare func(t *testing.T)
	}{
		{
			name: "no installation",
			prepare: func(t *testing.T) {
				previous := tailscale.DefaultScriptInstall
				tailscale.DefaultScriptInstall = tailscale.ScriptInstall{Dir: filepath.Join(t.TempDir(), "tailscale")}
				t.Cleanup(func() { tailscale.DefaultScriptInstall = previous })
			},
		},
		{
			name: "unreadable state",
			prepare: func(t *testing.T) {
				script, _ := fakeScriptInstall(t, "http://headscale.example.com")
				require.NoError(t, os.WriteFile(filepath.Join(script.Dir, "var", "tailscaled.state"), []byte("not json"), 0o600))
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			useBuiltinTailscaleForTest(t)
			tt.prepare(t)

			require.Error(t, rpcSwitchTailscaleToBuiltin())

			assert.False(t, config.TailscaleEnabled)
			assert.NoFileExists(t, configPath)
			assert.Nil(t, tailscaleNode)
		})
	}
}
