package udhcpc

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sync/atomic"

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
	logger        *zerolog.Logger
	process       *os.Process
	runOnce       sync.Once
	onLeaseChange func(lease *types.DHCPLease)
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
	return &DHCPClient{
		InterfaceName: options.InterfaceName,
		logger:        &l,
		leaseFile:     fmt.Sprintf(DHCPLeaseFile, options.InterfaceName),
		pidFile:       options.PidFile,
		onLeaseChange: options.OnLeaseChange,
	}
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

// Run starts the DHCP client and watches the lease file for changes.
// this is a blocking call.
func (c *DHCPClient) run() error {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	defer watcher.Close()

	for _, path := range c.getWatchPaths() {
		err = watcher.Add(path)
		if err != nil {
			c.logger.Error().
				Err(err).
				Str("path", path).
				Msg("failed to watch directory")
			return err
		}
	}

	err = c.loadLeaseFile()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}

	c.watchLeaseFile(watcher.Events, watcher.Errors)
	return nil
}

func (c *DHCPClient) watchLeaseFile(events <-chan fsnotify.Event, errs <-chan error) {
	defer c.lease.Store(nil)
	for {
		select {
		case event, ok := <-events:
			if !ok {
				return
			}
			if event.Name != c.leaseFile || !event.Has(fsnotify.Write|fsnotify.Create|fsnotify.Remove|fsnotify.Rename) {
				continue
			}
		case err, ok := <-errs:
			if !ok {
				return
			}
			// A queue overflow can hide a removal or replacement.
			c.logger.Error().Err(err).Msg("error watching lease file, reloading")
		}
		if err := c.loadLeaseFile(); err != nil && !errors.Is(err, os.ErrNotExist) {
			c.logger.Error().Err(err).Msg("failed to reload DHCP lease")
		}
	}
}

func (c *DHCPClient) loadLeaseFile() error {
	data, err := os.ReadFile(c.leaseFile)
	if err != nil {
		c.lease.Store(nil)
		return err
	}

	lease := &Lease{}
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
		if previous.LeaseExpiry != nil && reflect.DeepEqual(&before, lease) {
			// A previous attempt to apply the resolver configuration may have failed.
			c.onLeaseChange(&previous.DHCPLease)
			return nil
		}
	}

	if _, err := lease.SetLeaseExpiry(); err != nil {
		c.logger.Debug().Err(err).Msg("could not calculate dhcp lease expiry")
	}
	c.lease.Store(lease)
	c.onLeaseChange(dhcpLease)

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

func (c *DHCPClient) Lease4() *types.DHCPLease {
	if lease := c.lease.Load(); lease != nil {
		return &lease.DHCPLease
	}
	return nil
}

func (c *DHCPClient) Lease6() *types.DHCPLease {
	// TODO: implement
	return nil
}

func (c *DHCPClient) SetIPv4(enabled bool) {
	// TODO: implement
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
