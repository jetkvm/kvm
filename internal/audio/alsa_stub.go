//go:build !linux || !cgo

package audio

import (
	"context"
	"fmt"
)

type ALSACapture struct{}

func OpenALSACapture(device string) (*ALSACapture, error) {
	return nil, fmt.Errorf("ALSA audio capture is not available for this build: %s", device)
}

func (*ALSACapture) SetGainDB(float64) {}

func (*ALSACapture) ReadEncoded(Codec) ([]byte, error) { return nil, ErrNoAudioData }

func (*ALSACapture) Close() error { return nil }

func OpenMicrophone(device, control string) (*Microphone, error) {
	return nil, fmt.Errorf("ALSA audio playback is not available for this build: %s", device)
}

func (m *Microphone) Run(ctx context.Context) error { return nil }

func (m *Microphone) Close() {}
