//go:build !linux

package audio

import "fmt"

type DirectALSACapture struct{}

func OpenDirectALSACapture(device string, gainDB float64) (*DirectALSACapture, error) {
	return nil, fmt.Errorf("direct ALSA ioctl audio capture is only available on Linux: %s", device)
}

func (*DirectALSACapture) ReadEncoded(Codec) ([]byte, error) { return nil, ErrNoAudioData }

func (*DirectALSACapture) Close() error { return nil }
