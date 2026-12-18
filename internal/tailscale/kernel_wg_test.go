//go:build linux

package tailscale

import (
	"os"
	"os/exec"
	"syscall"
	"testing"

	"github.com/google/nftables"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const wgMuxTestEnv = "JETKVM_WG_MUX_TEST_NAMESPACE"

func TestOpenKernelWGFallsBackWhenUserspaceForced(t *testing.T) {
	t.Setenv("JETKVM_TAILSCALE_USERSPACE", "1")
	kwg, err := openKernelWG(t.Logf, "tailscale0")
	assert.Nil(t, kwg)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "JETKVM_TAILSCALE_USERSPACE=1")
}

func TestWGMuxRulesInstallAndRemove(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root for a private network namespace: sudo go test ./internal/tailscale/ -run TestWGMuxRules")
	}
	if os.Getenv(wgMuxTestEnv) == "" {
		cmd := exec.Command("/proc/self/exe", "-test.run=^TestWGMuxRulesInstallAndRemove$", "-test.v")
		cmd.Env = append(os.Environ(), wgMuxTestEnv+"=1")
		cmd.SysProcAttr = &syscall.SysProcAttr{Unshareflags: syscall.CLONE_NEWNET}
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
		return
	}

	require.NoError(t, installWGMuxRules(41641, 41642))

	conn, err := nftables.New()
	require.NoError(t, err)
	tables, err := conn.ListTables()
	require.NoError(t, err)
	var found bool
	for _, tbl := range tables {
		if tbl.Name == wgMuxTable && tbl.Family == nftables.TableFamilyINet {
			found = true
			break
		}
	}
	assert.True(t, found, "expected table inet %s to exist", wgMuxTable)

	require.NoError(t, removeWGMuxRules())
	tables, err = conn.ListTables()
	require.NoError(t, err)
	for _, tbl := range tables {
		assert.NotEqual(t, wgMuxTable, tbl.Name)
	}
	require.NoError(t, removeWGMuxRules(), "removing twice must not fail")
}
