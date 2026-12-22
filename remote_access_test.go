package kvm

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCloudRegistrationSurvivesDisconnect(t *testing.T) {
	withLocalAccessGate(t)
	withCloudAdopted(t)
	require.True(t, rpcGetCloudState().Online)
	setCloudConnectionState(CloudConnectionStateDisconnected)
	state := rpcGetCloudState()
	assert.True(t, state.Connected)
	assert.False(t, state.Online)
}

func TestStoppedClientsReportStoredState(t *testing.T) {
	withScriptInstalledTailscale(t, false, "")
	tsPath, nbPath := tailscaleStatePath, netbirdStatePath
	t.Cleanup(func() { tailscaleStatePath, netbirdStatePath = tsPath, nbPath })
	tailscaleStatePath, netbirdStatePath = t.TempDir(), t.TempDir()

	nbConfig := filepath.Join(netbirdStatePath, "config.json")
	require.NoError(t, os.WriteFile(nbConfig, []byte(`{"DisableDNS":true}`), 0o600))
	ts, err := rpcGetTailscaleStatus()
	require.NoError(t, err)
	nb, err := rpcGetNetbirdStatus()
	require.NoError(t, err)
	// Missing means the firmware cannot tell the UI whether to offer setup.
	for _, status := range []any{ts, nb} {
		data, err := json.Marshal(status)
		require.NoError(t, err)
		assert.Contains(t, string(data), `"hasStoredState":false`)
	}

	require.NoError(t, os.WriteFile(filepath.Join(tailscaleStatePath, "tailscaled.state"), []byte(`{}`), 0o600))
	require.NoError(t, os.WriteFile(nbConfig, []byte(`{"PrivateKey":"saved"}`), 0o600))
	ts, err = rpcGetTailscaleStatus()
	require.NoError(t, err)
	nb, err = rpcGetNetbirdStatus()
	require.NoError(t, err)
	assert.False(t, ts.HasStoredState, "a store created before login has no saved profile")
	assert.False(t, ts.Enabled)
	assert.True(t, nb.HasStoredState)
	assert.False(t, nb.Enabled)
}
