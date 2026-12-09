package kvm

import (
	"testing"

	"github.com/guregu/null/v6"

	"github.com/jetkvm/kvm/internal/network/types"
)

func TestShouldRebootForNetworkChange(t *testing.T) {
	base := func() *types.NetworkConfig {
		return &types.NetworkConfig{
			DHCPClient: null.StringFrom("udhcpc"),
			Hostname:   null.StringFrom("jetkvm"),
			IPv4Mode:   null.StringFrom("dhcp"),
			IPv6Mode:   null.StringFrom("slaac"),
		}
	}

	for _, c := range []struct {
		name   string
		change func(*types.NetworkConfig)
		reboot bool
	}{
		{"hostname only", func(n *types.NetworkConfig) { n.Hostname = null.StringFrom("office-kvm") }, false},
		{"IPv4 mode", func(n *types.NetworkConfig) { n.IPv4Mode = null.StringFrom("disabled") }, true},
		{"hostname and IPv4 mode", func(n *types.NetworkConfig) {
			n.Hostname = null.StringFrom("office-kvm")
			n.IPv4Mode = null.StringFrom("disabled")
		}, true},
		{"DHCP client", func(n *types.NetworkConfig) { n.DHCPClient = null.StringFrom("jetdhcpc") }, true},
		{"IPv6 mode with udhcpc", func(n *types.NetworkConfig) { n.IPv6Mode = null.StringFrom("disabled") }, true},
	} {
		next := base()
		c.change(next)
		if reboot, _ := shouldRebootForNetworkChange(base(), next); reboot != c.reboot {
			t.Errorf("%s: reboot = %v, want %v", c.name, reboot, c.reboot)
		}
	}
}
