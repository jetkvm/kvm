package jetdhcpc

import (
	"net"
	"testing"
	"time"

	"github.com/insomniacslk/dhcp/dhcpv4"
	"github.com/insomniacslk/dhcp/dhcpv4/nclient4"
)

func TestLeaseNameAndExpiryFromACK(t *testing.T) {
	ack, err := dhcpv4.New(
		dhcpv4.WithYourIP(net.IPv4(10, 1, 1, 107)),
		dhcpv4.WithOption(dhcpv4.OptHostName("jetkvm1")),
		dhcpv4.WithOption(dhcpv4.OptDomainName("wl.lan")),
		dhcpv4.WithOption(dhcpv4.OptIPAddressLeaseTime(time.Hour)),
	)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now().Add(-15 * time.Minute)
	lease := fromNclient4Lease(&nclient4.Lease{ACK: ack, CreationTime: start}, "eth0").ToDHCPLease()
	if lease.HostName != "jetkvm1" || lease.Domain != "wl.lan" {
		t.Fatalf("unexpected DHCP name %q and domain %q", lease.HostName, lease.Domain)
	}
	if want := start.Add(time.Hour); lease.LeaseExpiry == nil || !lease.LeaseExpiry.Equal(want) {
		t.Fatalf("lease expiry = %v, want %v", lease.LeaseExpiry, want)
	}
}
