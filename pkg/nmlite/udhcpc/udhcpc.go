package udhcpc

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"time"

	"github.com/jetkvm/kvm/internal/sync"

	"github.com/fsnotify/fsnotify"
	"github.com/jetkvm/kvm/internal/network/types"
	"github.com/rs/zerolog"
)

const (
	DHCPLeaseFile = "/run/udhcpc.%s.info"
	DHCPPidFile   = "/run/udhcpc.%s.pid"
)

type DHCPClient struct {
	types.DHCPClient
	InterfaceName string
	leaseFile     string
	pidFile       string
	lease         atomic.Pointer[Lease]
	preEnableFile atomic.Pointer[time.Time]
	lastLeaseRead time.Time // monotonic reference for the watcher
	lastWallTime  time.Time // corresponding wall time
	logger        *zerolog.Logger
	processMu     sync.Mutex
	process       *os.Process
	runOnce       sync.Once
	onLeaseChange func(lease *types.DHCPLease)
	renewLease    func() error
}

type DHCPClientOptions struct {
	InterfaceName string
	PidFile       string
	Logger        *zerolog.Logger
	OnLeaseChange func(lease *types.DHCPLease)
}

var defaultLogger = zerolog.New(os.Stdout).Level(zerolog.InfoLevel)

func NewDHCPClient(options *DHCPClientOptions) *DHCPClient {
	if options.Logger == nil {
		options.Logger = &defaultLogger
	}

	l := options.Logger.With().Str("interface", options.InterfaceName).Logger()
	now := time.Now()
	c := &DHCPClient{
		InterfaceName: options.InterfaceName,
		logger:        &l,
		leaseFile:     fmt.Sprintf(DHCPLeaseFile, options.InterfaceName),
		lastLeaseRead: now,
		lastWallTime:  now.Round(0),
		pidFile:       options.PidFile,
		onLeaseChange: options.OnLeaseChange,
	}
	c.renewLease = c.Renew
	return c
}

func (c *DHCPClient) getWatchPaths() []string {
	watchPaths := make(map[string]any)
	watchPaths[filepath.Dir(c.leaseFile)] = nil

	if c.pidFile != "" {
		watchPaths[filepath.Dir(c.pidFile)] = nil
	}

	paths := make([]string, 0)
	for path := range watchPaths {
		paths = append(paths, path)
	}
	return paths
}

func (c *DHCPClient) run() error {
	watcher, watchErr := fsnotify.NewWatcher()
	if watchErr == nil {
		defer watcher.Close()
		for _, path := range c.getWatchPaths() {
			if watchErr = watcher.Add(path); watchErr != nil {
				break
			}
		}
	}

	// Import DNS settings even if the watcher cannot start. A file left
	// behind on another network cannot authorize a hostname on its own.
	if err := c.loadLeaseFile(false); err != nil && !errors.Is(err, os.ErrNotExist) {
		c.logger.Warn().Err(err).Msg("failed to read the initial DHCP lease")
	}
	if watchErr != nil {
		return watchErr
	}

	// Ask udhcpc for a fresh lease once we can observe the reply.
	if lease := c.GetLease(); lease != nil && lease.HostName != "" {
		if err := c.renewLease(); err != nil {
			c.logger.Warn().Err(err).Msg("could not refresh the initial DHCP lease")
		}
	}
	c.watchLeaseFile(watcher.Events, watcher.Errors)
	return nil
}

func (c *DHCPClient) watchLeaseFile(events <-chan fsnotify.Event, errs <-chan error) {
	defer c.lease.Store(nil)
	for {
		var observed bool
		select {
		case event, ok := <-events:
			if !ok {
				return
			}
			if event.Name != c.leaseFile || !event.Has(fsnotify.Write|fsnotify.Create|fsnotify.Remove|fsnotify.Rename) {
				continue
			}
			observed = event.Has(fsnotify.Write | fsnotify.Create)
		case err, ok := <-errs:
			if !ok {
				return
			}
			// A queue overflow can hide a removal or replacement.
			c.logger.Error().Err(err).Msg("error watching lease file, reloading")
		}
		if err := c.loadLeaseFile(observed); err != nil && !errors.Is(err, os.ErrNotExist) {
			c.logger.Error().Err(err).Msg("failed to reload DHCP lease")
		}
	}
}

func (c *DHCPClient) loadLeaseFile(observed bool) error {
	started := time.Now()
	file, err := os.Open(c.leaseFile)
	if err != nil {
		c.lease.Store(nil)
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		c.lease.Store(nil)
		return err
	}
	data, err := io.ReadAll(file)
	if err != nil {
		c.lease.Store(nil)
		return err
	}

	lease := &Lease{modified: info.ModTime(), observed: observed}
	if err := UnmarshalDHCPCLease(lease, string(data)); err != nil {
		c.lease.Store(nil)
		return err
	}
	if lease.IPAddress == nil {
		c.lease.Store(nil)
		c.logger.Info().
			Interface("lease", lease).
			Msg("udhcpc lease cleared")
		return nil
	}

	dhcpLease := lease.ToDHCPLease()
	msg := "udhcpc lease updated"
	if previous := c.lease.Load(); previous == nil {
		msg = "udhcpc lease loaded"
	} else {
		// Keep the monotonic deadline when multiple events report the same file.
		before := *previous
		before.LeaseExpiry = nil
		if !lease.observed {
			before.observed = false
		}
		if reflect.DeepEqual(&before, lease) {
			// A previous attempt to apply the resolver configuration may have failed.
			c.onLeaseChange(&previous.DHCPLease)
			return nil
		}
	}

	// Advance the previous wall clock by the monotonic time since that read.
	// Sample before opening the file so a write during the read is covered too.
	now := time.Now()
	projected := c.lastWallTime.Add(now.Sub(c.lastLeaseRead))
	var refresh bool
	if _, err := lease.setLeaseExpiry(now, projected); err != nil {
		c.logger.Debug().Err(err).Msg("could not calculate dhcp lease expiry")
	} else if observed {
		// A resync may read a new file before its queued write event.
		// Only a confirmed write can advance the clock reference.
		c.lastLeaseRead = started
		c.lastWallTime = started.Round(0)
		// A timestamp on the new clock is indistinguishable from a delayed
		// write on the old clock. Ask once for a fresh deadline after a
		// rollback of at least one DHCP lease time unit (one second).
		refresh = lease.Uptime == 0 && lease.HostName != "" &&
			!lease.modified.After(now) && projected.Sub(now) >= time.Second
	}
	c.lease.Store(lease)
	c.onLeaseChange(dhcpLease)
	if refresh {
		if err := c.renewLease(); err != nil {
			c.logger.Warn().Err(err).Msg("failed to refresh DHCP lease after clock rollback")
		}
	}

	c.logger.Info().
		Str("ip", lease.IPAddress.String()).
		Str("leaseTime", lease.LeaseTime.String()).
		Interface("data", lease).
		Msg(msg)

	return nil
}

func (c *DHCPClient) GetLease() *Lease {
	return c.lease.Load()
}

func (c *DHCPClient) Domain() string {
	if lease := c.lease.Load(); lease != nil {
		return lease.Domain
	}
	return ""
}

// Lease4 exposes only leases observed on this attachment.
func (c *DHCPClient) Lease4() *types.DHCPLease {
	lease := c.lease.Load()
	if lease == nil || !lease.observed {
		return nil
	}
	if blocked := c.preEnableFile.Load(); blocked != nil && (blocked.IsZero() || blocked.Equal(lease.modified)) {
		return nil
	}
	return &lease.DHCPLease
}

func (c *DHCPClient) Lease6() *types.DHCPLease {
	// TODO: implement
	return nil
}

func (c *DHCPClient) SetIPv4(enabled bool) {
	if !enabled {
		c.preEnableFile.Store(&time.Time{})
		return
	}
	if blocked := c.preEnableFile.Load(); blocked == nil || !blocked.IsZero() {
		return
	}
	// A notification for this version may still be queued. Only a new
	// write can authorize a lease after DHCP is re-enabled.
	info, err := os.Stat(c.leaseFile)
	if errors.Is(err, os.ErrNotExist) {
		c.preEnableFile.Store(nil)
	} else if err == nil {
		modified := info.ModTime()
		c.preEnableFile.Store(&modified)
	} else {
		c.logger.Warn().Err(err).Msg("failed to identify lease file on DHCP enable")
	}
}

func (c *DHCPClient) SetIPv6(enabled bool) {
	// TODO: implement
}

func (c *DHCPClient) SetOnLeaseChange(callback func(lease *types.DHCPLease)) {
	c.onLeaseChange = callback
}

func (c *DHCPClient) Start() error {
	c.runOnce.Do(func() {
		go func() {
			err := c.run()
			if err != nil {
				c.logger.Error().Err(err).Msg("failed to run udhcpc")
			}
		}()
	})
	return nil
}

func (c *DHCPClient) Stop() error {
	return c.KillProcess() // udhcpc already has KillProcess()
}
