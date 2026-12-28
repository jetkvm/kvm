//go:build !linux || !arm || !cgo

package videosend

import "errors"

type engine struct{}

func newEngine(*srtpKeys) *engine { return nil }

func (*engine) close() {}

func (*engine) packetize(*stream, []byte, uint32, uint32, uint8) int { return 0 }

func (*engine) payload(uint32) []byte { return nil }

func (*engine) forget(uint32) {}

func (*engine) send(*route, uint32, int) error { return errors.ErrUnsupported }

func (*engine) resend(*route, uint16) (bool, error) { return false, errors.ErrUnsupported }
