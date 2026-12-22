package kvm

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"time"

	"github.com/jetkvm/kvm/internal/audio"
	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
)

const (
	micOwnerIdle   = 500 * time.Millisecond
	micPacketLimit = 1500
	micRetry       = 100 * time.Millisecond
)

type MicrophoneState struct {
	Enabled bool `json:"enabled"`
	Active  bool `json:"active"`
	Open    bool `json:"open"`
	Sharing bool `json:"sharing"`
	audio.MicStats
	Error string `json:"error,omitempty"`
}

type micService struct {
	lifecycle sync.Mutex
	cancel    context.CancelFunc
	done      chan struct{}

	mu        sync.Mutex
	mic       *audio.Microphone
	owner     *webrtc.TrackRemote
	ownerSeen time.Time
	lastErr   error
}

var microphone micService

func (s *micService) sync(enabled bool) {
	s.lifecycle.Lock()
	defer s.lifecycle.Unlock()
	running := s.cancel != nil
	switch {
	case enabled && !running:
		ctx, cancel := context.WithCancel(context.Background())
		s.cancel, s.done = cancel, make(chan struct{})
		go s.run(ctx, s.done)
	case !enabled && running:
		s.cancel()
		<-s.done
		s.cancel, s.done = nil, nil
	}
}

func (s *micService) run(ctx context.Context, done chan<- struct{}) {
	defer close(done)
	micLogger.Info().Msg("microphone service started")
	defer micLogger.Info().Msg("microphone service stopped")
	backoff := micRetry
	for ctx.Err() == nil {
		card := alsaGadgetCard()
		m, err := audio.OpenMicrophone("hw:"+card+",0", "hw:"+card)
		if err != nil {
			s.setError(err)
			micLogger.Debug().Err(err).Dur("retry_in", backoff).Msg("microphone open failed")
			sleepContext(ctx, backoff)
			backoff = min(2*backoff, 2*time.Second)
			continue
		}
		backoff = micRetry
		s.setMic(m, nil)
		micLogger.Info().Str("card", card).Msg("microphone opened")
		err = m.Run(ctx)
		s.setMic(nil, err)
		m.Close()
		if ctx.Err() != nil {
			return
		}
		micLogger.Warn().Err(err).Msg("microphone stopped; opening it again")
		sleepContext(ctx, micRetry)
	}
}

func (s *micService) setMic(m *audio.Microphone, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mic = m
	s.lastErr = err
}

func (s *micService) setError(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastErr = err
}

func (s *micService) accept(track *webrtc.TrackRemote, now time.Time) *audio.Microphone {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.owner != track && now.Sub(s.ownerSeen) < micOwnerIdle {
		return nil
	}
	s.owner, s.ownerSeen = track, now
	return s.mic
}

func (s *micService) release(track *webrtc.TrackRemote) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.owner == track {
		s.owner = nil
		s.ownerSeen = time.Time{}
	}
}

func (s *micService) state() MicrophoneState {
	s.mu.Lock()
	m, owner, seen, lastErr := s.mic, s.owner, s.ownerSeen, s.lastErr
	s.mu.Unlock()
	st := MicrophoneState{
		Enabled: config != nil && config.UsbDevices != nil && config.UsbDevices.Microphone,
		Active:  gadget != nil && gadget.EffectiveDevices().Microphone,
		Open:    m != nil,
		Sharing: owner != nil && time.Since(seen) < micOwnerIdle,
	}
	if m != nil {
		st.MicStats = m.Stats()
	} else if lastErr != nil {
		st.Error = lastErr.Error()
	}
	return st
}

func micCodec(track *webrtc.TrackRemote) (audio.Codec, bool) {
	switch strings.ToLower(track.Codec().MimeType) {
	case strings.ToLower(webrtc.MimeTypeG722):
		return audio.CodecG722, true
	case strings.ToLower(webrtc.MimeTypePCMU):
		return audio.CodecPCMU, true
	}
	return 0, false
}

func receiveMicrophone(track *webrtc.TrackRemote) {
	defer microphone.release(track)
	codec, ok := micCodec(track)
	if !ok {
		micLogger.Warn().Str("codec", track.Codec().MimeType).Msg("browser sends microphone audio in a codec the device cannot decode")
	}
	micLogger.Info().Str("codec", track.Codec().MimeType).Uint32("ssrc", uint32(track.SSRC())).Msg("browser microphone track started")
	defer micLogger.Info().Uint32("ssrc", uint32(track.SSRC())).Msg("browser microphone track ended")
	buf := make([]byte, micPacketLimit)
	var pkt rtp.Packet
	for {
		n, _, err := track.Read(buf)
		if err != nil {
			return
		}
		if !ok || pkt.Unmarshal(buf[:n]) != nil || len(pkt.Payload) == 0 {
			continue
		}
		m := microphone.accept(track, time.Now())
		if m == nil {
			continue
		}
		m.Push(audio.MicPacket{Codec: codec, Timestamp: pkt.Timestamp, Payload: bytes.Clone(pkt.Payload)})
	}
}

func rpcGetMicrophoneState() MicrophoneState {
	return microphone.state()
}
