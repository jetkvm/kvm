package udhcpc

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/jetkvm/kvm/internal/network/types"
)

func TestLeaseFileReplacementAndRemoval(t *testing.T) {
	client := NewDHCPClient(&DHCPClientOptions{OnLeaseChange: func(*types.DHCPLease) {}})
	client.leaseFile = filepath.Join(t.TempDir(), "udhcpc.eth0.info")
	load := func(name, lifetime string) {
		t.Helper()
		data := "ip=10.1.1.107\nhostname=" + name + "\ndomain=wl.lan\nlease=" + lifetime + "\n"
		if err := os.WriteFile(client.leaseFile, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if err := client.loadLeaseFile(); err != nil {
			t.Fatal(err)
		}
	}
	load("old", "1")
	if lease := client.Lease4(); lease == nil || lease.LeaseExpiry == nil || !lease.LeaseExpiry.Before(time.Now()) {
		t.Fatalf("reloading a stale lease must not renew it: %+v", lease)
	}
	load("jetkvm1", "4294967295")
	lease := client.Lease4()
	if lease == nil || lease.HostName != "jetkvm1" || lease.Domain != "wl.lan" || lease.LeaseExpiry == nil || !lease.LeaseExpiry.After(time.Now()) {
		t.Fatalf("expected a current lease for jetkvm1.wl.lan, got %+v", lease)
	}
	if err := os.Remove(client.leaseFile); err != nil {
		t.Fatal(err)
	}
	if err := client.loadLeaseFile(); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if lease := client.Lease4(); lease != nil {
		t.Fatalf("removed lease is still available: %+v", lease)
	}
}

func TestLeaseExpiryAfterClockSync(t *testing.T) {
	now := time.Date(2026, 12, 16, 8, 0, 0, 0, time.UTC)
	// The lease file was written before the clock was set. At most five
	// minutes have elapsed since the router granted the one-hour lease.
	lease := Lease{}
	lease.LeaseTime = time.Hour
	expiry, err := lease.setLeaseExpiry(now, 5*time.Minute)
	if err != nil || !expiry.Equal(now.Add(55*time.Minute)) {
		t.Fatalf("expiry after clock sync = %v, %v", expiry, err)
	}
	// A backward correction must not extend an expired legacy lease.
	lease.LeaseTime = 4 * time.Minute
	afterCorrection := now.Add(-2 * time.Minute)
	expiry, err = lease.setLeaseExpiry(afterCorrection, 10*time.Minute)
	if err != nil || !expiry.Before(afterCorrection) {
		t.Fatalf("expired lease accepted after a backward clock correction: %v, %v", expiry, err)
	}

	lease.LeaseTime = time.Hour
	lease.Uptime = 2 * time.Minute
	expiry, err = lease.setLeaseExpiry(now, 5*time.Minute)
	if err != nil || !expiry.Equal(now.Add(57*time.Minute)) {
		t.Fatalf("expiry with a recorded acquisition time = %v, %v", expiry, err)
	}
}

func TestLeaseWatcherResync(t *testing.T) {
	var applied []*types.DHCPLease
	client := NewDHCPClient(&DHCPClientOptions{OnLeaseChange: func(lease *types.DHCPLease) {
		applied = append(applied, lease)
	}})
	client.leaseFile = filepath.Join(t.TempDir(), "udhcpc.eth0.info")
	if err := os.WriteFile(client.leaseFile, []byte("ip=10.1.1.107\nhostname=rack\nlease=4294967295\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := client.loadLeaseFile(); err != nil {
		t.Fatal(err)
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
	if len(applied) != 2 || applied[0].LeaseExpiry == nil || applied[1].LeaseExpiry == nil || !applied[0].LeaseExpiry.Equal(*applied[1].LeaseExpiry) {
		t.Fatalf("duplicate write should retry the same lease without moving its deadline: %+v", applied)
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
