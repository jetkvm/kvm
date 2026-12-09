package tailscale

import (
	"context"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"tailscale.com/ipn"
	"tailscale.com/ipn/store"
	"tailscale.com/types/logger"
)

func newScriptInstall(t *testing.T) ScriptInstall {
	t.Helper()
	root := t.TempDir()
	s := ScriptInstall{
		Dir: filepath.Join(root, "tailscale"),
		InitScripts: []string{
			filepath.Join(root, "userdata", "init.d", "S22tailscale"),
			filepath.Join(root, "etc", "init.d", "S22tailscale"),
		},
		CLILink: filepath.Join(root, "bin", "tailscale"),
	}
	require.NoError(t, os.MkdirAll(filepath.Dir(s.CLILink), 0o755))
	require.NoError(t, os.MkdirAll(s.Dir, 0o755))
	require.NoError(t, os.WriteFile(s.binary(), []byte("cli"), 0o755))
	for _, script := range s.InitScripts {
		require.NoError(t, os.MkdirAll(filepath.Dir(script), 0o755))
		require.NoError(t, os.WriteFile(script, []byte("#!/bin/sh\n"), 0o755))
	}
	require.NoError(t, os.Symlink(s.binary(), s.CLILink))
	return s
}

func runFakeDaemon(t *testing.T, s ScriptInstall) {
	t.Helper()
	runFakeDaemonScript(t, s, "read line")
}

func runFakeDaemonScript(t *testing.T, s ScriptInstall, script string) {
	t.Helper()
	data, err := os.ReadFile("/bin/sh")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(s.daemon(), data, 0o755))

	cmd := exec.Command(s.daemon(), "-c", script)
	_, err = cmd.StdinPipe()
	require.NoError(t, err)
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
	require.Eventually(t, func() bool { return len(s.daemonPIDs()) == 1 }, 5*time.Second, 10*time.Millisecond)
}

func recordDaemonStarts(t *testing.T, s ScriptInstall) string {
	t.Helper()
	marker := filepath.Join(t.TempDir(), "started")
	require.NoError(t, os.Remove(s.daemon()))
	require.NoError(t, os.WriteFile(s.daemon(), []byte("#!/bin/sh\necho started >> "+marker+"\n"), 0o755))
	return marker
}

func assertDaemonRestarted(t *testing.T, marker string) {
	t.Helper()
	assert.Eventually(t, func() bool {
		_, err := os.Stat(marker)
		return err == nil
	}, 5*time.Second, 10*time.Millisecond, "the script tailscaled was not started again")
}

func TestSwitchToBuiltinKeepsTailnetIdentity(t *testing.T) {
	control := startTestControl(t)
	s := newScriptInstall(t)

	scriptNode := startTestNode(t, control, filepath.Join(s.Dir, "var"), "", &testLink{})
	before := login(t, control, scriptNode)
	edited, err := scriptNode.lc.EditPrefs(context.Background(), &ipn.MaskedPrefs{
		Prefs: ipn.Prefs{
			AdvertiseRoutes: []netip.Prefix{netip.MustParsePrefix("10.9.0.0/24")},
			RouteAll:        true,
		},
		AdvertiseRoutesSet: true,
		RouteAllSet:        true,
	})
	require.NoError(t, err)
	require.Len(t, edited.AdvertiseRoutes, 1)
	require.True(t, edited.RouteAll)
	require.NoError(t, scriptNode.Close())
	runFakeDaemon(t, s)

	require.NoError(t, os.MkdirAll(filepath.Join(s.removedDir(), "var"), 0o755))
	builtinDir := filepath.Join(t.TempDir(), "builtin")
	controlURL, err := s.ControlURL()
	require.NoError(t, err)
	require.NoError(t, s.SwitchToBuiltin(builtinDir))
	assert.False(t, s.Installed())
	require.NoError(t, s.RemoveLeftovers())

	assert.Equal(t, control.HTTPTestServer.URL, controlURL)
	assert.Empty(t, s.daemonPIDs())
	assert.NoDirExists(t, s.Dir)
	assert.NoDirExists(t, s.removedDir())
	for _, script := range s.InitScripts {
		assert.NoFileExists(t, script)
	}
	_, err = os.Lstat(s.CLILink)
	assert.ErrorIs(t, err, os.ErrNotExist)

	builtin := startTestNode(t, control, builtinDir, "", &testLink{})
	after := waitForStatus(t, builtin, "the node to reconnect without a login", running)
	assert.Equal(t, before.Self.TailscaleIPs, after.Self.TailscaleIPs)
	assert.Len(t, control.AllNodes(), 1)

	prefs, err := builtin.lc.GetPrefs(context.Background())
	require.NoError(t, err)
	assert.Empty(t, prefs.AdvertiseRoutes)
	assert.False(t, prefs.RouteAll)
}

func TestSwitchToBuiltinKeepsScriptInstallWhenStateCannotMove(t *testing.T) {
	control := startTestControl(t)
	s := newScriptInstall(t)

	scriptNode := startTestNode(t, control, filepath.Join(s.Dir, "var"), "", &testLink{})
	login(t, control, scriptNode)
	require.NoError(t, scriptNode.Close())
	runFakeDaemon(t, s)
	marker := recordDaemonStarts(t, s)

	blocker := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(blocker, nil, 0o600))

	require.Error(t, s.SwitchToBuiltin(filepath.Join(blocker, "builtin")))

	assert.Empty(t, s.daemonPIDs())
	assertDaemonRestarted(t, marker)
	assert.True(t, s.Installed())
	assert.FileExists(t, s.stateFile())
	for _, script := range s.InitScripts {
		assert.FileExists(t, script)
	}
}

func TestStopDaemonFindsReplacedBinary(t *testing.T) {
	s := newScriptInstall(t)
	runFakeDaemon(t, s)
	require.NoError(t, os.Remove(s.daemon()))
	require.NoError(t, os.WriteFile(s.daemon(), []byte("new"), 0o755))

	require.NoError(t, s.stopDaemon())

	assert.Empty(t, s.daemonPIDs())
}

func TestRestoreAfterSwitchBringsBackScriptInstall(t *testing.T) {
	control := startTestControl(t)
	s := newScriptInstall(t)

	scriptNode := startTestNode(t, control, filepath.Join(s.Dir, "var"), "", &testLink{})
	login(t, control, scriptNode)
	require.NoError(t, scriptNode.Close())
	runFakeDaemon(t, s)
	marker := recordDaemonStarts(t, s)
	require.NoError(t, s.SwitchToBuiltin(filepath.Join(t.TempDir(), "builtin")))
	require.False(t, s.Installed())
	require.NoFileExists(t, marker)

	require.NoError(t, s.Restore())

	assertDaemonRestarted(t, marker)
	assert.True(t, s.Installed())
	assert.FileExists(t, s.stateFile())
	for _, script := range s.InitScripts {
		assert.FileExists(t, script)
	}
	assert.NoDirExists(t, s.removedDir())
}

func TestStopDaemonKillsDaemonThatIgnoresTerm(t *testing.T) {
	previous := scriptStopTimeout
	scriptStopTimeout = 300 * time.Millisecond
	t.Cleanup(func() { scriptStopTimeout = previous })

	s := newScriptInstall(t)
	runFakeDaemonScript(t, s, `trap "" TERM; read line`)

	require.NoError(t, s.stopDaemon())

	assert.Empty(t, s.daemonPIDs())
}

func TestStopDaemonFindsDaemonInSymlinkedFolder(t *testing.T) {
	real := newScriptInstall(t)
	runFakeDaemon(t, real)
	link := filepath.Join(t.TempDir(), "tailscale")
	require.NoError(t, os.Symlink(real.Dir, link))
	s := ScriptInstall{Dir: link}

	require.Len(t, s.daemonPIDs(), 1)
	require.NoError(t, s.stopDaemon())

	assert.Empty(t, real.daemonPIDs())
}

func TestStopDaemonFindsDaemonReplacedBySymlink(t *testing.T) {
	s := newScriptInstall(t)
	runFakeDaemon(t, s)
	target := filepath.Join(t.TempDir(), "tailscaled")
	require.NoError(t, os.WriteFile(target, []byte("new"), 0o755))
	require.NoError(t, os.Remove(s.daemon()))
	require.NoError(t, os.Symlink(target, s.daemon()))

	require.Len(t, s.daemonPIDs(), 1)
	require.NoError(t, s.stopDaemon())

	assert.Empty(t, s.daemonPIDs())
}

func TestSwitchToBuiltinRestartsDaemonWhenFolderCannotMove(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can rename in a read-only folder")
	}
	s := newScriptInstall(t)
	runFakeDaemon(t, s)
	marker := recordDaemonStarts(t, s)
	parent := filepath.Dir(s.Dir)
	require.NoError(t, os.Chmod(parent, 0o555))
	t.Cleanup(func() { _ = os.Chmod(parent, 0o755) })

	require.Error(t, s.SwitchToBuiltin(filepath.Join(t.TempDir(), "builtin")))

	assert.Empty(t, s.daemonPIDs())
	assertDaemonRestarted(t, marker)
	assert.True(t, s.Installed())
}

func TestScriptInstallControlURL(t *testing.T) {
	tests := []struct {
		name  string
		prefs string
	}{
		{name: "never logged in"},
		{name: "default control server", prefs: `{"ControlURL":"` + DefaultControlURL + `"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newScriptInstall(t)
			if tt.prefs != "" {
				st, err := store.New(logger.Discard, s.stateFile())
				require.NoError(t, err)
				require.NoError(t, st.WriteState(ipn.CurrentProfileStateKey, []byte("profile-1")))
				require.NoError(t, st.WriteState("profile-1", []byte(tt.prefs)))
			}

			controlURL, err := s.ControlURL()

			require.NoError(t, err)
			assert.Empty(t, controlURL)
		})
	}
}

func TestSwitchToBuiltinWithoutLoginNeedsLogin(t *testing.T) {
	control := startTestControl(t)
	s := newScriptInstall(t)
	runFakeDaemon(t, s)
	require.NoFileExists(t, s.stateFile())
	builtinDir := filepath.Join(t.TempDir(), "builtin")

	require.NoError(t, s.SwitchToBuiltin(builtinDir))

	builtin := startTestNode(t, control, builtinDir, "", &testLink{})
	waitForStatus(t, builtin, "a login URL", needsLogin)
}

func TestRemoveLeftoversRemovesTheRestWhenOneFails(t *testing.T) {
	s := newScriptInstall(t)
	require.NoError(t, os.Remove(s.InitScripts[0]))
	require.NoError(t, os.MkdirAll(filepath.Join(s.InitScripts[0], "busy"), 0o755))
	require.NoError(t, os.MkdirAll(s.removedDir(), 0o755))

	require.Error(t, s.RemoveLeftovers())

	assert.NoFileExists(t, s.InitScripts[1])
	_, err := os.Lstat(s.CLILink)
	assert.ErrorIs(t, err, os.ErrNotExist)
	assert.NoDirExists(t, s.removedDir())
}
