package kvm

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jetkvm/kvm/internal/tailscale"
	"tailscale.com/ipn"
	"tailscale.com/ipn/store"
	tslogger "tailscale.com/types/logger"
)

func withScriptInstalledTailscale(t *testing.T, installed bool, statusJSON string) {
	t.Helper()
	previousConfig, previousPath := config, configPath
	previousCheck, previousExec := tailscale.CheckInstalled, tailscale.ExecCommand
	t.Cleanup(func() {
		config, configPath = previousConfig, previousPath
		tailscale.CheckInstalled, tailscale.ExecCommand = previousCheck, previousExec
	})

	defaults := getDefaultConfig()
	config = &defaults
	configPath = filepath.Join(t.TempDir(), "kvm_config.json")
	tailscale.CheckInstalled = func() bool { return installed }
	tailscale.ExecCommand = func(args ...string) ([]byte, error) {
		if !installed {
			return nil, errors.New("tailscale: not found")
		}
		return []byte(statusJSON), nil
	}
}

func TestTailscaleStatusReportsScriptInstallWhileBuiltinIsOff(t *testing.T) {
	withScriptInstalledTailscale(t, true, `{"BackendState":"Running","Self":{"HostName":"kvm","TailscaleIPs":["100.80.1.2"]}}`)

	status, err := rpcGetTailscaleStatus()
	require.NoError(t, err)

	assert.False(t, status.Builtin)
	assert.True(t, status.Running)
	assert.Equal(t, []string{"100.80.1.2"}, status.Self.TailscaleIPs)
}

func TestTailscaleStatusOffersBuiltinClientWithoutScriptInstall(t *testing.T) {
	withScriptInstalledTailscale(t, false, "")

	status, err := rpcGetTailscaleStatus()
	require.NoError(t, err)

	assert.True(t, status.Installed)
	assert.True(t, status.Builtin)
	assert.False(t, status.Enabled)
	assert.False(t, status.Running)
}

func TestEnableTailscaleIsRefusedWhileScriptInstallExists(t *testing.T) {
	withScriptInstalledTailscale(t, true, `{"BackendState":"Running"}`)

	require.Error(t, rpcSetTailscaleEnabled(true))

	assert.False(t, config.TailscaleEnabled)
	assert.Nil(t, tailscaleNode)
	status, err := rpcGetTailscaleStatus()
	require.NoError(t, err)
	assert.False(t, status.Builtin)
}

func TestBuiltinTailscaleTurnsOffBesideScriptInstall(t *testing.T) {
	withScriptInstalledTailscale(t, true, `{"BackendState":"Running"}`)
	config.TailscaleEnabled = true

	require.Error(t, startTailscaleLocked(""))

	assert.Nil(t, tailscaleNode)
	assert.False(t, config.TailscaleEnabled)
	status, err := rpcGetTailscaleStatus()
	require.NoError(t, err)
	assert.False(t, status.Builtin)
	assert.True(t, status.Running)

	tailscale.CheckInstalled = func() bool { return false }
	status, err = rpcGetTailscaleStatus()
	require.NoError(t, err)
	assert.True(t, status.Builtin)
	assert.False(t, status.Enabled)
	assert.Empty(t, status.Error)
}

func withUnreadableStoredState(t *testing.T) string {
	t.Helper()
	previousStatePath := tailscaleStatePath
	t.Cleanup(func() { tailscaleStatePath = previousStatePath })
	tailscaleStatePath = t.TempDir()
	stateFile := filepath.Join(tailscaleStatePath, "tailscaled.state")
	require.NoError(t, os.WriteFile(stateFile, []byte("not json"), 0o600))
	return stateFile
}

func TestControlURLChangeBetweenDefaultFormsKeepsStoredIdentity(t *testing.T) {
	for _, tc := range []struct{ from, to string }{
		{"", tailscale.DefaultControlURL},
		{tailscale.DefaultControlURL, ""},
	} {
		t.Run(tc.from+" to "+tc.to, func(t *testing.T) {
			withScriptInstalledTailscale(t, false, "")
			stateFile := withUnreadableStoredState(t)
			config.TailscaleControlURL = tc.from

			require.NoError(t, rpcSetTailscaleControlURL(tc.to))

			assert.FileExists(t, stateFile)
			assert.Equal(t, tc.to, config.TailscaleControlURL)
		})
	}
}

func TestStoppedClientKeepsControlURLWhenLogoutFails(t *testing.T) {
	withScriptInstalledTailscale(t, false, "")
	stateFile := withUnreadableStoredState(t)
	config.TailscaleControlURL = "http://old.example.com"

	require.Error(t, rpcSetTailscaleControlURL("http://new.example.com"))

	assert.Equal(t, "http://old.example.com", config.TailscaleControlURL)
	assert.FileExists(t, stateFile)
}

func TestControlURLChangeBesideScriptInstallLeavesBuiltinState(t *testing.T) {
	withScriptInstalledTailscale(t, true, `{"BackendState":"Running"}`)
	stateFile := withUnreadableStoredState(t)
	config.TailscaleControlURL = "http://old.example.com"

	require.NoError(t, rpcSetTailscaleControlURL("http://new.example.com"))

	assert.Equal(t, "http://new.example.com", config.TailscaleControlURL)
	assert.FileExists(t, stateFile)
}

func TestSwitchToBuiltinKeepsScriptInstallWhenConfigCannotBeSaved(t *testing.T) {
	withScriptInstalledTailscale(t, true, `{"BackendState":"Running"}`)
	previousScript := tailscale.DefaultScriptInstall
	t.Cleanup(func() { tailscale.DefaultScriptInstall = previousScript })

	root := t.TempDir()
	tailscale.DefaultScriptInstall = tailscale.ScriptInstall{
		Dir:         filepath.Join(root, "tailscale"),
		InitScripts: []string{filepath.Join(root, "S22tailscale")},
		CLILink:     filepath.Join(root, "tailscale-link"),
	}
	cli := filepath.Join(root, "tailscale", "tailscale")
	require.NoError(t, os.MkdirAll(filepath.Join(root, "tailscale", "var"), 0o755))
	require.NoError(t, os.WriteFile(cli, []byte("cli"), 0o755))
	st, err := store.New(tslogger.Discard, filepath.Join(root, "tailscale", "var", "tailscaled.state"))
	require.NoError(t, err)
	require.NoError(t, st.WriteState(ipn.CurrentProfileStateKey, []byte("profile-1")))
	require.NoError(t, st.WriteState("profile-1", []byte(`{"ControlURL":"http://headscale.example.com"}`)))
	configPath = filepath.Join(root, "missing", "kvm_config.json")

	require.Error(t, rpcSwitchTailscaleToBuiltin())

	assert.FileExists(t, cli)
	assert.False(t, config.TailscaleEnabled)
	assert.Empty(t, config.TailscaleControlURL)
}
