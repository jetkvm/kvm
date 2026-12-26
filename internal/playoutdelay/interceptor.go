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
// maximum of video is 0 too, unless the viewer asks for another; see Factory.
//
// Reference: https://webrtc.googlesource.com/src/+/HEAD/docs/native-code/rtp-hdrext/playout-delay/README.md
package playoutdelay

import (
	"strings"

	"github.com/pion/interceptor"
	"github.com/pion/rtp"
)

const URI = "http://www.webrtc.org/experiments/rtp-hdrext/playout-delay"

// Factory creates the playout-delay interceptor of one session.
//
// VideoMax10ms is the maximum of the video packets in 10 ms units. With 0,
// Chrome hands each frame to the compositor as it arrives. With a small
// maximum, Chrome selects the newest frame at each refresh of the screen. Chrome
// decides that at the first frame of a stream, so the value cannot change
// later.
type Factory struct {
	VideoMax10ms uint8
}

func (f *Factory) NewInterceptor(_ string) (interceptor.Interceptor, error) {
	return &playoutDelayInterceptor{videoMax10ms: f.VideoMax10ms}, nil
}

type playoutDelayInterceptor struct {
	interceptor.NoOp
	videoMax10ms uint8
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
	payload := []byte{0, 0, 0}
	if strings.HasPrefix(strings.ToLower(info.MimeType), "video/") {
		payload[2] = i.videoMax10ms
	}
	return interceptor.RTPWriterFunc(func(
		header *rtp.Header,
		rtpPayload []byte,
		attributes interceptor.Attributes,
	) (int, error) {
		if err := header.SetExtension(extID, payload); err != nil {
			return 0, err
		}
		return writer.Write(header, rtpPayload, attributes)
	})
}
