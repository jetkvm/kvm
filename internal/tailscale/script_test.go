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
)

func newScriptInstall(t *testing.T) ScriptInstall {
	t.Helper()
	root := t.TempDir()
	s := ScriptInstall{
		Dir:        filepath.Join(root, "tailscale"),
		InitScript: filepath.Join(root, "init.d", "S22tailscale"),
		CLILink:    filepath.Join(root, "bin", "tailscale"),
	}
	require.NoError(t, os.MkdirAll(filepath.Dir(s.InitScript), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Dir(s.CLILink), 0o755))
	require.NoError(t, os.MkdirAll(s.Dir, 0o755))
	require.NoError(t, os.WriteFile(s.binary(), []byte("cli"), 0o755))
	require.NoError(t, os.WriteFile(s.InitScript, []byte("#!/bin/sh\n"), 0o755))
	require.NoError(t, os.Symlink(s.binary(), s.CLILink))
	return s
}

func runFakeDaemon(t *testing.T, s ScriptInstall) {
	t.Helper()
	sleep, err := exec.LookPath("sleep")
	require.NoError(t, err)
	data, err := os.ReadFile(sleep)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(s.daemon(), data, 0o755))

	cmd := exec.Command(s.daemon(), "60")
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
	assert.NoFileExists(t, s.InitScript)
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

	blocker := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(blocker, nil, 0o600))

	require.Error(t, s.SwitchToBuiltin(filepath.Join(blocker, "builtin")))

	assert.True(t, s.Installed())
	assert.FileExists(t, s.stateFile())
	assert.FileExists(t, s.InitScript)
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
	require.NoError(t, s.SwitchToBuiltin(filepath.Join(t.TempDir(), "builtin")))
	require.False(t, s.Installed())

	require.NoError(t, s.Restore())

	assert.True(t, s.Installed())
	assert.FileExists(t, s.stateFile())
	assert.FileExists(t, s.InitScript)
	assert.NoDirExists(t, s.removedDir())
}

func TestStopDaemonKillsDaemonThatIgnoresTerm(t *testing.T) {
	previous := scriptStopTimeout
	scriptStopTimeout = 300 * time.Millisecond
	t.Cleanup(func() { scriptStopTimeout = previous })

	s := newScriptInstall(t)
	data, err := os.ReadFile("/bin/sh")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(s.daemon(), data, 0o755))
	cmd := exec.Command(s.daemon(), "-c", `trap "" TERM; while :; do sleep 1; done`)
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
