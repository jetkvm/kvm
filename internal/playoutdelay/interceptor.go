// Package playoutdelay implements the WebRTC playout-delay RTP header
// extension (http://www.webrtc.org/experiments/rtp-hdrext/playout-delay).
//
// Chrome's adaptive jitter buffer is one-way: it grows when packet timing
// gets jittery (e.g. the JetKVM H.264 encoder emitting variable-size frames
// during high-motion content like fullscreen YouTube on the host) and
// stubbornly refuses to shrink back, leaving the "Playback Delay" graph
// stuck at hundreds of milliseconds until the page is reloaded. Receiver-
// side knobs like jitterBufferTarget / playoutDelayHint /
// setMinimumJitterBufferDelay all cap the steady-state floor but cannot
// pull a ratcheted buffer back down.
//
// The playout-delay extension is the sender-side counterpart: each outgoing
// RTP packet carries the desired minimum and maximum playout delay (in
// 10 ms increments). Chrome honours it as an authoritative override of its
// adaptive logic. We send min=max=0 on audio packets, which keeps the
// receiver pinned at the absolute floor, and min=0 on video packets. The
// maximum of video is 0 too, unless the viewer asks for another; see SetVideoMax.
//
// Reference: https://webrtc.googlesource.com/src/+/HEAD/docs/native-code/rtp-hdrext/playout-delay/README.md
package playoutdelay

import (
	"strings"
	"sync/atomic"

	"github.com/pion/interceptor"
	"github.com/pion/rtp"
)

const URI = "http://www.webrtc.org/experiments/rtp-hdrext/playout-delay"

// Factory creates the playout-delay interceptor of one session.
type Factory struct {
	videoMax10ms atomic.Uint32
}

func New(videoMax10ms uint8) *Factory {
	f := &Factory{}
	f.SetVideoMax(videoMax10ms)
	return f
}

// SetVideoMax sets the maximum of the next video packets in 10 ms units. With
// 0, Chrome hands each frame to the compositor as it arrives. With a small
// maximum, Chrome selects the newest frame at each refresh of the screen. Chrome
// takes a change from 0 when the video element gets its source again. It does
// not take a change to 0 in the same session.
func (f *Factory) SetVideoMax(max10ms uint8) {
	f.videoMax10ms.Store(uint32(max10ms))
}

func (f *Factory) VideoMax() uint8 {
	return uint8(f.videoMax10ms.Load()) //nolint:gosec // SetVideoMax takes a uint8
}

func (f *Factory) NewInterceptor(_ string) (interceptor.Interceptor, error) {
	return &playoutDelayInterceptor{factory: f}, nil
}

type playoutDelayInterceptor struct {
	interceptor.NoOp
	factory *Factory
}

func (i *playoutDelayInterceptor) BindLocalStream(
	info *interceptor.StreamInfo,
	writer interceptor.RTPWriter,
) interceptor.RTPWriter {
	var extID uint8
	for _, ext := range info.RTPHeaderExtensions {
		if ext.URI == URI {
			extID = uint8(ext.ID) //nolint:gosec // SDP IDs are 1..14
			break
		}
	}
	if extID == 0 {
		return writer
	}

	// The body is 12 bits of minimum and 12 bits of maximum, big-endian.
	video := strings.HasPrefix(strings.ToLower(info.MimeType), "video/")
	return interceptor.RTPWriterFunc(func(
		header *rtp.Header,
		rtpPayload []byte,
		attributes interceptor.Attributes,
	) (int, error) {
		payload := []byte{0, 0, 0}
		if video {
			payload[2] = i.factory.VideoMax()
		}
		if err := header.SetExtension(extID, payload); err != nil {
			return 0, err
		}
		return writer.Write(header, rtpPayload, attributes)
	})
}
