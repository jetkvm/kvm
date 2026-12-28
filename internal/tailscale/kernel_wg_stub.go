//go:build !linux

package tailscale

import (
	"errors"

	"tailscale.com/client/local"
)

type KernelWGLink struct{}

func openKernelWG(func(format string, args ...any), string) (*KernelWGLink, error) {
	return nil, errors.New("kernel wireguard is only supported on Linux")
}

func (k *KernelWGLink) close() error {
	return nil
}

func startKernelNode(NodeOptions, *KernelWGLink) (*local.Client, func() error, error) {
	return nil, nil, errors.New("kernel wireguard is only supported on Linux")
}
