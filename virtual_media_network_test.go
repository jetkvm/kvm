package kvm

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNetworkMediaSettingsNormalize(t *testing.T) {
	s := NetworkMediaSettings{Server: ` \\nas.local\ `, Share: "/isos/", Path: `/linux\\\ubuntu.iso`, Username: " brad "}
	require.NoError(t, s.normalize())
	assert.Equal(t, NetworkMediaSettings{Protocol: "auto", Server: "nas.local", Share: "isos", Path: `linux\ubuntu.iso`, Username: "brad"}, s)
	assert.Equal(t, "smb://nas.local/isos/linux/ubuntu.iso", s.displayURL())

	for name, s := range map[string]NetworkMediaSettings{
		"protocol":     {Protocol: "cifs", Server: "nas", Share: "isos", Path: "a.iso"},
		"no server":    {Share: "isos", Path: "a.iso"},
		"share in url": {Server: "nas/isos", Share: "isos", Path: "a.iso"},
		"no share":     {Server: "nas", Path: "a.iso"},
		"leaves share": {Server: "nas", Share: "isos", Path: "linux/../../secret.iso"},
	} {
		assert.Error(t, s.normalize(), name)
	}
}

func withNetworkMediaConfig(t *testing.T, saved ...NetworkMediaSettings) {
	t.Helper()
	prev, prevPath := config, configPath
	cfg := getDefaultConfig()
	cfg.SavedNetworkMedia = saved
	config = &cfg
	configPath = filepath.Join(t.TempDir(), "kvm_config.json")
	t.Cleanup(func() { config, configPath = prev, prevPath })
}

func TestResolveNetworkMediaPassword(t *testing.T) {
	withNetworkMediaConfig(t, NetworkMediaSettings{Server: "nas", Share: "isos", Username: "brad", Password: "secret"})

	s := NetworkMediaSettings{Server: "nas", Share: "isos", Username: "brad", Password: networkMediaPasswordMask}
	require.NoError(t, resolveNetworkMediaPassword(nil, &s))
	assert.Equal(t, "secret", s.Password)

	typed := NetworkMediaSettings{Server: "other", Password: "typed"}
	require.NoError(t, resolveNetworkMediaPassword(nil, &typed))
	assert.Equal(t, "typed", typed.Password)

	other := NetworkMediaSettings{Server: "nas", Share: "C$", Path: "x.iso", Username: "brad", Password: networkMediaPasswordMask}
	require.NoError(t, resolveNetworkMediaPassword(nil, &other), "another share on the same server keeps the login")

	// An API token below Admin may use a saved password only for its own image.
	control := &APIToken{Role: APIRoleControl}
	other.Password = networkMediaPasswordMask
	assert.ErrorIs(t, resolveNetworkMediaPassword(control, &other), errNetworkMediaPassword)
	same := NetworkMediaSettings{Server: "nas", Share: "isos", Username: "brad", Password: networkMediaPasswordMask}
	require.NoError(t, resolveNetworkMediaPassword(control, &same))
	assert.Equal(t, "secret", same.Password)
	admin := &APIToken{Role: APIRoleAdmin}
	other.Password = networkMediaPasswordMask
	require.NoError(t, resolveNetworkMediaPassword(admin, &other))

	// The saved password is never sent to another server or user.
	for _, s := range []NetworkMediaSettings{
		{Server: "evil", Share: "isos", Username: "brad"},
		{Server: "nas", Share: "isos", Username: "admin"},
		{Server: "nas", Share: "isos", Username: "brad", Domain: "CORP"},
	} {
		s.Password = networkMediaPasswordMask
		assert.ErrorIs(t, resolveNetworkMediaPassword(nil, &s), errNetworkMediaPassword, s)
	}
}

func TestNetworkMediaSettingsSaveAndDelete(t *testing.T) {
	withNetworkMediaConfig(t)

	require.NoError(t, rpcSetNetworkMediaSettings(NetworkMediaSettings{Server: "nas", Share: "isos", Path: "a.iso", Username: "brad", Password: "secret"}))
	require.NoError(t, rpcSetNetworkMediaSettings(NetworkMediaSettings{Server: "nas2", Share: "isos", Path: "b.iso", Username: "eve", Password: "other"}))
	got, err := rpcGetNetworkMediaSettings()
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, "nas2", got[0].Server, "newest first")
	assert.Equal(t, networkMediaPasswordMask, got[1].Password, "a saved password never leaves the device")

	got[1].Path = "c.iso" // the mask keeps that login's own password
	require.NoError(t, rpcSetNetworkMediaSettings(got[1]))
	require.Len(t, config.SavedNetworkMedia, 3)
	assert.Equal(t, "secret", config.SavedNetworkMedia[0].Password)

	require.NoError(t, rpcDeleteNetworkMediaSettings(`\\nas2\isos\b.iso`))
	assert.Len(t, config.SavedNetworkMedia, 2)
	require.NoError(t, rpcDeleteNetworkMediaSettings(""), "deletes them all")
	assert.Empty(t, config.SavedNetworkMedia)
}
