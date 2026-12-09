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

	static := func(dns []string) *types.IPv4StaticConfig {
		return &types.IPv4StaticConfig{
			Address: null.StringFrom("192.168.1.50"),
			Netmask: null.StringFrom("255.255.255.0"),
			DNS:     dns,
		}
	}
	dhcp := func(*types.NetworkConfig) {}
	fixed := func(n *types.NetworkConfig) {
		n.IPv4Mode = null.StringFrom("static")
		n.IPv4Static = static(nil)
	}

	for _, c := range []struct {
		name   string
		from   func(*types.NetworkConfig)
		change func(*types.NetworkConfig)
		reboot bool
	}{
		{"hostname only", dhcp, func(n *types.NetworkConfig) { n.Hostname = null.StringFrom("office-kvm") }, false},
		{"IPv4 mode", dhcp, func(n *types.NetworkConfig) { n.IPv4Mode = null.StringFrom("disabled") }, true},
		{"hostname and IPv4 mode", dhcp, func(n *types.NetworkConfig) {
			n.Hostname = null.StringFrom("office-kvm")
			n.IPv4Mode = null.StringFrom("disabled")
		}, true},
		{"DHCP client", dhcp, func(n *types.NetworkConfig) { n.DHCPClient = null.StringFrom("jetdhcpc") }, true},
		{"IPv6 mode with udhcpc", dhcp, func(n *types.NetworkConfig) { n.IPv6Mode = null.StringFrom("disabled") }, true},
		{"static fields filled from the lease with DHCP", dhcp, func(n *types.NetworkConfig) { n.IPv4Static = static(nil) }, false},
		{"empty DNS list with a static address", fixed, func(n *types.NetworkConfig) { n.IPv4Static = static([]string{}) }, false},
		{"static address", fixed, func(n *types.NetworkConfig) { n.IPv4Static.Address = null.StringFrom("192.168.1.51") }, true},
		{"static DNS", fixed, func(n *types.NetworkConfig) { n.IPv4Static = static([]string{"1.1.1.1"}) }, true},
	} {
		previous, next := base(), base()
		c.from(previous)
		c.from(next)
		c.change(next)
		if reboot, _ := shouldRebootForNetworkChange(previous, next); reboot != c.reboot {
			t.Errorf("%s: reboot = %v, want %v", c.name, reboot, c.reboot)
		}
	}
}
