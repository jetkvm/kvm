//go:build !(linux && arm)

package uvc

import "context"

type Device struct{}

func Open(Config) (*Device, error) { return nil, ErrUnsupported }

func (d *Device) PushFrame([]byte) {}

func (d *Device) Stats() Stats { return Stats{} }

func (d *Device) Run(ctx context.Context) error { return ErrUnsupported }
