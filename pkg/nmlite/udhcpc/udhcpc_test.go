package udhcpc

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/jetkvm/kvm/internal/network/types"
)

func TestLeaseWatcherResync(t *testing.T) {
	var applied []*types.DHCPLease
	client := NewDHCPClient(&DHCPClientOptions{OnLeaseChange: func(lease *types.DHCPLease) {
		applied = append(applied, lease)
	}})
	client.leaseFile = filepath.Join(t.TempDir(), "udhcpc.eth0.info")
	if err := os.WriteFile(client.leaseFile, []byte("ip=10.1.1.107\nhostname=rack\ndomain=wl.lan\ndns=10.1.1.1\nlease=3600\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := client.loadLeaseFile(time.Time{}); err != nil {
		t.Fatal(err)
	}
	if len(applied) != 1 || len(applied[0].DNS) != 1 || applied[0].DNS[0].String() != "10.1.1.1" {
		t.Fatal("startup did not import DNS settings")
	}
	if client.Lease4() != nil {
		t.Fatal("startup trusted a lease file from an unknown attachment")
	}
	events := make(chan fsnotify.Event)
	errs := make(chan error)
	done := make(chan struct{})
	go func() {
		defer close(done)
		client.watchLeaseFile(events, errs)
	}()
	t.Cleanup(func() {
		close(events)
		<-done
	})

	// Sending the next event on the unbuffered channel waits for the reload.
	events <- fsnotify.Event{Name: client.leaseFile, Op: fsnotify.Write}
	events <- fsnotify.Event{Name: "other"}
	first := client.Lease4()
	if first == nil || first.HostName != "rack" || first.Domain != "wl.lan" || first.LeaseExpiry == nil || !first.LeaseExpiry.After(time.Now()) {
		t.Fatalf("expected a current lease for rack.wl.lan, got %+v", first)
	}
	events <- fsnotify.Event{Name: client.leaseFile, Op: fsnotify.Write}
	events <- fsnotify.Event{Name: "other"}
	if len(applied) != 3 || applied[2].LeaseExpiry == nil || !first.LeaseExpiry.Equal(*applied[2].LeaseExpiry) {
		t.Fatalf("duplicate write should retry the same lease without moving its deadline: %+v", applied)
	}
	// The firmware rewrites the same DHCP options on renewal. Use an old
	// wall timestamp to simulate an unset clock at the time of the write.
	data := []byte("ip=10.1.1.107\nhostname=rack\ndomain=wl.lan\ndns=10.1.1.1\nlease=3600\n")
	if err := os.WriteFile(client.leaseFile, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(client.leaseFile, time.Unix(5, 0), time.Unix(5, 0)); err != nil {
		t.Fatal(err)
	}
	before := time.Now()
	events <- fsnotify.Event{Name: client.leaseFile, Op: fsnotify.Write}
	events <- fsnotify.Event{Name: "other"}
	renewed := client.Lease4()
	if renewed == nil || renewed.LeaseExpiry == nil || renewed.LeaseExpiry.Add(-renewed.LeaseTime).Before(before) {
		t.Fatalf("live renewal without an acquisition timestamp stayed stale: %+v", renewed)
	}

	if err := os.Remove(client.leaseFile); err != nil {
		t.Fatal(err)
	}
	errs <- fsnotify.ErrEventOverflow
	events <- fsnotify.Event{Name: "other"}
	if client.Lease4() != nil {
		t.Fatal("lost removal event left a stale lease after queue overflow")
	}
}
