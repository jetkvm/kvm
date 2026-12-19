//go:build linux

package tailscale

import (
	"net/netip"
	"os"
	"os/exec"
	"syscall"
	"testing"

	"github.com/google/nftables"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"tailscale.com/types/ipproto"
	"tailscale.com/types/views"
	"tailscale.com/wgengine/filter"
	"tailscale.com/wgengine/filter/filtertype"
)

const (
	wgMuxTestEnv    = "JETKVM_WG_MUX_TEST_NAMESPACE"
	tsFilterTestEnv = "JETKVM_TS_FILTER_TEST_NAMESPACE"
)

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

func TestKernelTSFilterEnforcesPolicy(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root for a private network namespace: sudo go test ./internal/tailscale/ -run TestKernelTSFilterEnforcesPolicy")
	}
	if os.Getenv(tsFilterTestEnv) == "" {
		cmd := exec.Command("/proc/self/exe", "-test.run=^TestKernelTSFilterEnforcesPolicy$", "-test.v")
		cmd.Env = append(os.Environ(), tsFilterTestEnv+"=1")
		cmd.SysProcAttr = &syscall.SysProcAttr{Unshareflags: syscall.CLONE_NEWNET}
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
		return
	}

	tailnet := forwardNamespace(t, forwardTun, func(f forwardFamily) (string, string, string) {
		return f.routerOnTun, f.tailnetPeer, f.routerOnTun
	})
	allowedPort := forwardEchoLocal(t)
	blockedPort := forwardEchoLocal(t)

	selfAddrs := []netip.Prefix{netip.MustParsePrefix("100.64.0.1/32")}
	matches := []filter.Match{
		{
			IPProto: views.SliceOf([]ipproto.Proto{ipproto.TCP}),
			Srcs:    []netip.Prefix{netip.MustParsePrefix("100.64.0.2/32")},
			Dsts: []filtertype.NetPortRange{
				{
					Net:   netip.MustParsePrefix("100.64.0.1/32"),
					Ports: filtertype.PortRange{First: uint16(allowedPort), Last: uint16(allowedPort)},
				},
				// Exit-node default-route permission must apply only to forward,
				// never opening unlisted local ports on input.
				{
					Net:   netip.MustParsePrefix("0.0.0.0/0"),
					Ports: filtertype.PortRange{First: 0, Last: 65535},
				},
			},
		},
	}

	require.NoError(t, installTSFilterRules(forwardTun, false, matches, selfAddrs, nil))

	seen, err := forwardDial(tailnet, "100.64.0.1", allowedPort)
	require.NoError(t, err, "allowed peer and port must pass packet filter")
	assert.Equal(t, "100.64.0.2", seen)

	_, err = forwardDial(tailnet, "100.64.0.1", blockedPort)
	assert.Error(t, err, "unlisted port must be blocked by packet filter even when 0.0.0.0/0 exit-node rule is present")

	// Shields-up mode must block all new inbound connections on tun.
	require.NoError(t, installTSFilterRules(forwardTun, true, matches, selfAddrs, nil))
	_, err = forwardDial(tailnet, "100.64.0.1", allowedPort)
	assert.Error(t, err, "shields-up must block even previously allowed ports")

	require.NoError(t, removeTSFilterRules())
	require.NoError(t, removeTSFilterRules(), "removing twice must not fail")
}
