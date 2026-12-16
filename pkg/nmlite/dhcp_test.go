package nmlite

import (
	"testing"

	"github.com/jetkvm/kvm/internal/network/types"
	"github.com/rs/zerolog"
)

// Like udhcpc, the system client can retain its lease when IPv4 DHCP is disabled.
type systemLeaseClient struct {
	types.DHCPClient
}

func (systemLeaseClient) SetIPv4(bool) {}
func (systemLeaseClient) Lease4() *types.DHCPLease {
	return &types.DHCPLease{HostName: "jetkvm1"}
}

func TestDHCPLeaseOnlyAvailableWhileRunning(t *testing.T) {
	logger := zerolog.Nop()
	client := &DHCPClient{client: systemLeaseClient{}, logger: &logger}
	iface := &InterfaceManager{dhcpClient: client}
	client.SetIPv4(true)
	if lease := iface.DHCPLease4(); lease == nil || lease.HostName != "jetkvm1" {
		t.Fatalf("missing active lease: %+v", lease)
	}
	client.SetIPv4(false)
	if iface.DHCPLease4() != nil {
		t.Fatal("DHCP lease still visible with IPv4 DHCP disabled")
	}
	client.SetIPv4(true)
	if err := client.Stop(); err != nil {
		t.Fatal(err)
	}
	if iface.DHCPLease4() != nil {
		t.Fatal("DHCP lease still visible after the client stopped")
	}
}
