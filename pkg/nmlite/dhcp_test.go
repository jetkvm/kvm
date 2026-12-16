package nmlite

import (
	"testing"
	"time"

	"github.com/jetkvm/kvm/internal/network/types"
	"github.com/rs/zerolog"
)

// Like udhcpc, the system client can retain its lease when IPv4 DHCP is disabled.
type systemLeaseClient struct {
	types.DHCPClient
	lease *types.DHCPLease
}

func (systemLeaseClient) SetIPv4(bool) {}
func (c systemLeaseClient) Lease4() *types.DHCPLease {
	return c.lease
}

func TestDHCPLeaseOnlyAvailableWhileRunning(t *testing.T) {
	logger := zerolog.Nop()
	expiry := time.Now().Add(30 * time.Minute)
	system := systemLeaseClient{lease: &types.DHCPLease{HostName: "jetkvm1", LeaseTime: time.Hour, LeaseExpiry: &expiry}}
	client := &DHCPClient{logger: &logger}
	iface := &InterfaceManager{dhcpClient: client}
	client.SetIPv4(true)
	client.client = system
	if lease := iface.DHCPLease4(); lease == nil || lease.HostName != "jetkvm1" {
		t.Fatalf("missing active lease: %+v", lease)
	}
	client.SetIPv4(false)
	if iface.DHCPLease4() != nil {
		t.Fatal("DHCP lease still visible with IPv4 DHCP disabled")
	}
	client.SetIPv4(true)
	if iface.DHCPLease4() != nil {
		t.Fatal("reenabling DHCP restored a stale lease")
	}
	newExpiry := time.Now().Add(time.Hour)
	client.client = systemLeaseClient{lease: &types.DHCPLease{HostName: "rack2", LeaseTime: time.Hour, LeaseExpiry: &newExpiry}}
	if lease := iface.DHCPLease4(); lease == nil || lease.HostName != "rack2" {
		t.Fatal("fresh lease unavailable after reenabling DHCP")
	}
	beforeDisconnect := client.client
	if err := client.Stop(); err != nil {
		t.Fatal(err)
	}
	if iface.DHCPLease4() != nil {
		t.Fatal("DHCP lease still visible after the client stopped")
	}
	client.client = beforeDisconnect
	if iface.DHCPLease4() != nil {
		t.Fatal("reloading a surviving lease file restored the previous network's name")
	}
}
