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
	renewals := 0
	client.renewLease = func() error {
		renewals++
		return nil
	}
	if err := os.WriteFile(client.leaseFile, []byte("ip=10.1.1.107\nhostname=rack\ndomain=wl.lan\ndns=10.1.1.1\nlease=3600\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := client.loadLeaseFile(false); err != nil {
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
	// The same options can be written again on renewal. An event that
	// was queued before re-enabling DHCP must not revive the old file.
	write := func(age time.Duration) {
		t.Helper()
		stamp := time.Now().Add(-age)
		if err := os.Chtimes(client.leaseFile, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	notify := func() {
		t.Helper()
		events <- fsnotify.Event{Name: client.leaseFile, Op: fsnotify.Write}
		events <- fsnotify.Event{Name: "other"}
	}
	write(2 * time.Minute)
	client.SetIPv4(false)
	client.SetIPv4(true)
	notify()
	if client.Lease4() != nil {
		t.Fatal("a queued event restored the pre-enable lease")
	}
	write(0)
	notify()
	renewed := client.Lease4()
	if renewed == nil || renewed.LeaseExpiry == nil || !renewed.LeaseExpiry.After(time.Now()) {
		t.Fatalf("fresh renewal unavailable: %+v", renewed)
	}

	write(2 * time.Hour)
	notify()
	if delayed := client.Lease4(); delayed == nil || delayed.LeaseExpiry == nil || !delayed.LeaseExpiry.Before(time.Now()) {
		t.Fatalf("a delayed event extended an expired lease: %+v", delayed)
	}

	// A write ten minutes before a one-hour rollback appears in the future.
	client.lastWallTime = client.lastWallTime.Add(time.Hour)
	write(-50 * time.Minute)
	notify()
	if lease := client.Lease4(); lease == nil || lease.LeaseExpiry == nil || time.Until(*lease.LeaseExpiry) < 49*time.Minute || time.Until(*lease.LeaseExpiry) > 51*time.Minute {
		t.Fatalf("lost the original deadline after a large rollback: %+v", lease)
	}

	// Simulate a one-hour rollback after the write. A resync sees the file
	// before its queued event. The 70-minute-old lease looks 10 minutes old.
	client.lastWallTime = client.lastWallTime.Add(time.Hour)
	write(10 * time.Minute)
	errs <- fsnotify.ErrEventOverflow
	notify()
	if delayed := client.Lease4(); delayed == nil || delayed.LeaseExpiry == nil || !delayed.LeaseExpiry.Before(time.Now()) {
		t.Fatalf("resync after clock rollback revived an expired lease: %+v", delayed)
	}
	notify()
	if renewals != 1 {
		t.Fatalf("expected one renewal for the ambiguous timestamp, got %d", renewals)
	}
	write(0)
	notify()
	if fresh := client.Lease4(); fresh == nil || fresh.LeaseExpiry == nil || time.Until(*fresh.LeaseExpiry) < 59*time.Minute || renewals != 1 {
		t.Fatalf("renewal after clock rollback unavailable: %+v", fresh)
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

func TestLeaseExpiryUsesAcquisitionUptime(t *testing.T) {
	lease := Lease{observed: true, modified: time.Now()}
	lease.LeaseTime = time.Second
	lease.Uptime = time.Second
	if _, err := os.Stat("/proc/uptime"); err != nil {
		t.Skip("system uptime unavailable")
	}
	expiry, err := lease.SetLeaseExpiry()
	if err != nil || !expiry.Before(time.Now()) {
		t.Fatalf("a new file timestamp extended an expired recorded lease: %v, %v", expiry, err)
	}
}
