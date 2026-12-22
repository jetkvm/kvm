//go:build linux

package kvm

import (
	"github.com/pojntfx/go-nbd/pkg/client"
)

func (d *NBDDevice) runClientConn() {
	err := client.Connect(d.clientConn, d.dev, &client.Options{
		ExportName: "jetkvm",
		BlockSize:  uint32(4 * 1024),
	})
	d.l.Info().Err(err).Msg("nbd client exited")

	// The kernel holds the unanswered reads until the connection is cleared,
	// and the USB gadget cannot eject the image before they end.
	if err := client.Disconnect(d.dev); err != nil {
		d.l.Debug().Err(err).Msg("nbd device already disconnected")
	}
}

func (d *NBDDevice) Close() {
	if d.dev != nil {
		err := client.Disconnect(d.dev)
		if err != nil {
			d.l.Warn().Err(err).Msg("error disconnecting nbd client")
		}
	}
	if d.listener != nil {
		_ = d.listener.Close()
	}
	if d.clientConn != nil {
		_ = d.clientConn.Close()
	}
	if d.serverConn != nil {
		_ = d.serverConn.Close()
	}
	// The client uses the device until it ends.
	d.client.Wait()
	if d.dev != nil {
		_ = d.dev.Close()
	}
}
