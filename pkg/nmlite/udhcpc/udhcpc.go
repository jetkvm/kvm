package udhcpc

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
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

	go func() {
		for {
			select {
			case event, ok := <-watcher.Events:
				if !ok {
					continue
				}
				if !event.Has(fsnotify.Write | fsnotify.Create | fsnotify.Remove | fsnotify.Rename) {
					continue
				}

				if event.Name == c.leaseFile {
					c.logger.Debug().
						Str("event", event.Op.String()).
						Str("path", event.Name).
						Msg("udhcpc lease file updated, reloading lease")
					_ = c.loadLeaseFile()
				}
			case err, ok := <-watcher.Errors:
				if !ok {
					return
				}
				c.logger.Error().Err(err).Msg("error watching lease file")
			}
		}
	}()

	// TODO: update udhcpc pid file
	// we'll comment this out for now because the pid might change
	// process := c.GetProcess()
	// if process == nil {
	// 	c.logger.Error().Msg("udhcpc process not found")
	// }

	// block the goroutine
	<-make(chan struct{})

	return nil
}

func (c *DHCPClient) loadLeaseFile() error {
	lease, err := c.readLeaseFile()
	if err != nil {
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

	msg := "udhcpc lease updated"
	if c.lease.Load() == nil {
		msg = "udhcpc lease loaded"
	}

	dhcpLease := lease.ToDHCPLease()
	c.lease.Store(lease)
	c.onLeaseChange(dhcpLease)

	c.logger.Info().
		Str("ip", lease.IPAddress.String()).
		Str("leaseTime", lease.LeaseTime.String()).
		Interface("data", lease).
		Msg(msg)

	return nil
}

func (c *DHCPClient) readLeaseFile() (*Lease, error) {
	file, err := os.Open(c.leaseFile)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(file)
	if err != nil {
		return nil, err
	}
	lease := &Lease{}
	if err := UnmarshalDHCPCLease(lease, string(data)); err != nil {
		return nil, err
	}
	if lease.IPAddress == nil || lease.LeaseTime <= 0 {
		return lease, nil
	}
	if lease.Uptime > 0 {
		if _, err := lease.SetLeaseExpiry(); err != nil {
			c.logger.Debug().Err(err).Msg("could not calculate dhcp lease expiry")
		}
	} else if info, err := file.Stat(); err == nil {
		// Older lease files omit uptime. Reloading one must not restart its lifetime.
		now := time.Now()
		if age := now.Sub(info.ModTime()); age >= 0 {
			expiry := now.Add(lease.LeaseTime - age)
			lease.LeaseExpiry = &expiry
		}
	}
	return lease, nil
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
