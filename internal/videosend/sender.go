package videosend

import (
	"errors"
	"math/rand/v2"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/dtls/v3"
	"github.com/pion/interceptor"
	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"

	"github.com/jetkvm/kvm/internal/playoutdelay"
)

// AbsSendTimeURI names the header extension that the browser estimates the
// bandwidth of the route from.
const AbsSendTimeURI = "http://www.webrtc.org/experiments/rtp-hdrext/abs-send-time"

const (
	pionInterval = time.Second
	lastIndex    = 1<<32 - 1<<16
	pacedBatch   = 16

	// With LimitResends, every resendShare video packets allow one packet to be
	// sent again, and resendBurst of them can be saved up. Without a limit, a
	// route that is too slow for the video loses the repeated packets too, and
	// the requests for them fill it: the KVM sent 58 Mbit/s for a video of 15.
	resendShare = 8
	resendBurst = 256
)

var errInterrupted = errors.New("the connection changed before the whole frame was sent")

type stream struct {
	ssrc            uint32
	payloadType     uint8
	playoutDelayID  uint8
	playoutDelayMax uint8
	absSendTimeID   uint8
	h265            bool
	writer          interceptor.RTPWriter
}

type Sender struct {
	interceptor.NoOp

	net          *routeNet
	playout      playoutdelay.Factory
	stream       atomic.Pointer[stream]
	limitResends atomic.Bool
	// overrun is true from an overrun until Overrun reports it.
	overrun atomic.Bool

	// frameMu keeps the packets of two frames apart: a paced send releases mu
	// between its batches. It is locked before mu.
	frameMu sync.Mutex

	mu            sync.Mutex
	keys          *srtpKeys
	engine        *engine
	closed        bool
	nextIndex     uint64
	timestamp     uint32
	baseTimestamp uint32
	lastPion      time.Time
	// resendCredit is in video packets: resendShare for each packet to resend.
	resendCredit int
	// overrunEnd is the first packet after the last overrun.
	overrunEnd uint64
}

// New returns a sender whose packets carry the playout delay of
// playout.
func New(playout playoutdelay.Factory) (*Sender, error) {
	n, err := newRouteNet()
	if err != nil {
		return nil, err
	}
	return &Sender{net: n, playout: playout, nextIndex: uint64(rand.N(1 << 15)), baseTimestamp: rand.Uint32(),
		resendCredit: resendBurst * resendShare}, nil
}

func (s *Sender) Configure(settings *webrtc.SettingEngine, registry *interceptor.Registry) error {
	settings.SetNet(s.net)
	settings.SetSRTPProtectionProfiles(dtls.SRTP_AES128_CM_HMAC_SHA1_80)
	keys := &keyExporter{onKeys: s.setKeys}
	settings.SetDTLSServerHelloMessageHook(keys.serverHello)
	settings.SetDTLSKeyLogWriter(keys)
	registry.Add(s)
	return settings.SetAnsweringDTLSRole(webrtc.DTLSRoleServer)
}

func (s *Sender) Watch(pc *webrtc.PeerConnection) {
	pc.SCTP().Transport().ICETransport().OnSelectedCandidatePairChange(func(*webrtc.ICECandidatePair) {
		s.net.current.Store(nil)
	})
}

func (s *Sender) Connected() bool {
	return s.stream.Load() != nil
}

func (s *Sender) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	s.engine.close()
	s.engine = nil
	return nil
}

func (s *Sender) setKeys(keys *srtpKeys) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keys = keys
	s.engine.close()
	s.engine = nil
}

func (s *Sender) NewInterceptor(string) (interceptor.Interceptor, error) {
	return s, nil
}

func (s *Sender) BindLocalStream(info *interceptor.StreamInfo, writer interceptor.RTPWriter) interceptor.RTPWriter {
	mimeType := strings.ToLower(info.MimeType)
	if !strings.HasPrefix(mimeType, "video/") {
		return writer
	}
	st := &stream{
		ssrc:            info.SSRC,
		payloadType:     info.PayloadType,
		playoutDelayMax: s.playout.VideoMax10ms,
		h265:            mimeType == strings.ToLower(webrtc.MimeTypeH265),
		writer:          writer,
	}
	for _, extension := range info.RTPHeaderExtensions {
		switch extension.URI {
		case playoutdelay.URI:
			st.playoutDelayID = uint8(extension.ID)
		case AbsSendTimeURI:
			st.absSendTimeID = uint8(extension.ID)
		}
	}
	if st.absSendTimeID != 0 {
		st.writer = interceptor.RTPWriterFunc(func(header *rtp.Header, payload []byte, attributes interceptor.Attributes) (int, error) {
			sendTime, err := rtp.NewAbsSendTimeExtension(time.Now()).Marshal()
			if err != nil {
				return 0, err
			}
			if err := header.SetExtension(st.absSendTimeID, sendTime); err != nil {
				return 0, err
			}
			return writer.Write(header, payload, attributes)
		})
	}
	s.stream.Store(st)
	return interceptor.RTPWriterFunc(func(header *rtp.Header, payload []byte, attributes interceptor.Attributes) (int, error) {
		header.SequenceNumber = uint16(s.nextIndex)
		header.Timestamp = s.timestamp
		s.nextIndex++
		return st.writer.Write(header, payload, attributes)
	})
}

func (s *Sender) UnbindLocalStream(info *interceptor.StreamInfo) {
	if st := s.stream.Load(); st != nil && st.ssrc == info.SSRC {
		s.stream.CompareAndSwap(st, nil)
	}
}

func (s *Sender) BindRTCPReader(reader interceptor.RTCPReader) interceptor.RTCPReader {
	return interceptor.RTCPReaderFunc(func(b []byte, a interceptor.Attributes) (int, interceptor.Attributes, error) {
		n, attributes, err := reader.Read(b, a)
		if err != nil {
			return 0, nil, err
		}
		if attributes == nil {
			attributes = make(interceptor.Attributes)
		}
		packets, err := attributes.GetRTCPPackets(b[:n])
		if err != nil {
			return 0, nil, err
		}
		for _, packet := range packets {
			if nack, ok := packet.(*rtcp.TransportLayerNack); ok {
				s.resend(nack)
			}
		}
		return n, attributes, nil
	})
}

// LimitResends is for a source that sends a keyframe when Overrun reports
// one.
func (s *Sender) LimitResends(limit bool) {
	s.limitResends.Store(limit)
}

// Overrun reports whether the browser lost more packets since the last call
// than the sender sends again.
func (s *Sender) Overrun() bool {
	return s.overrun.Swap(false)
}

func (s *Sender) resend(nack *rtcp.TransportLayerNack) {
	st, r := s.stream.Load(), s.net.current.Load()
	if st == nil || r == nil || nack.MediaSSRC != st.ssrc {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.engine == nil {
		return
	}
	limit := s.limitResends.Load()
	for _, pair := range nack.Nacks {
		pair.Range(func(sequence uint16) bool {
			if !limit {
				_, err := s.engine.resend(r, sequence)
				return err == nil
			}
			if int16(sequence-uint16(s.overrunEnd)) < 0 && s.nextIndex-s.overrunEnd < 1<<15 {
				// The rest of its frame was not sent again.
				return true
			}
			if s.resendCredit < resendShare {
				s.overrunEnd = s.nextIndex
				s.overrun.Store(true)
				return false
			}
			sent, err := s.engine.resend(r, sequence)
			if sent {
				s.resendCredit -= resendShare
			}
			return err == nil
		})
	}
}

func (s *Sender) WriteFrame(track *webrtc.TrackLocalStaticSample, frame []byte, elapsed time.Duration) (timestamp uint32, sent bool, err error) {
	s.frameMu.Lock()
	defer s.frameMu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stream.Load() == nil {
		return 0, false, nil
	}

	s.timestamp = s.baseTimestamp + uint32(elapsed*90/time.Millisecond)
	direct, err := s.writeDirect(frame)
	if !direct && err == nil {
		s.lastPion = time.Now()
		err = track.WriteSample(media.Sample{Data: frame})
	}
	return s.timestamp, err == nil, err
}

func (s *Sender) writeDirect(frame []byte) (sent bool, err error) {
	st, r := s.stream.Load(), s.net.current.Load()
	if st == nil || r == nil || s.keys == nil || s.closed || len(frame) == 0 || s.nextIndex > lastIndex {
		return false, nil
	}
	if s.engine == nil {
		if s.engine = newEngine(s.keys); s.engine == nil {
			s.keys = nil
			return false, nil
		}
	}

	first := uint32(s.nextIndex)
	count := s.engine.packetize(st, frame, first, s.timestamp)
	if count <= 0 {
		return false, nil
	}
	s.nextIndex += uint64(count)
	s.resendCredit = min(s.resendCredit+count, resendBurst*resendShare)
	if now := time.Now(); now.Sub(s.lastPion) >= pionInterval {
		s.lastPion = now
		header := &rtp.Header{
			Version:        2,
			Marker:         count == 1,
			PayloadType:    st.payloadType,
			SequenceNumber: uint16(first),
			Timestamp:      s.timestamp,
			SSRC:           st.ssrc,
		}
		if _, err := st.writer.Write(header, s.engine.payload(first), interceptor.Attributes{}); err == nil {
			s.engine.forget(first)
			first++
			count--
		}
	}
	if count == 0 {
		return true, nil
	}
	return true, s.sendPackets(r, first, count)
}

// sendPackets is called with mu locked, and unlocks it while it waits between
// the batches of a paced route, so that lost packets are sent again meanwhile.
func (s *Sender) sendPackets(r *route, first uint32, count int) (err error) {
	e := s.engine
	next := time.Now()
	for {
		n := count
		if r.pace > 0 {
			n = min(count, pacedBatch)
		}
		if sendErr := e.send(r, first, n); sendErr != nil {
			err = sendErr
		}
		first += uint32(n)
		count -= n
		if count == 0 {
			return err
		}

		next = next.Add(time.Duration(n) * time.Duration(r.pace) * time.Microsecond)
		s.mu.Unlock()
		time.Sleep(time.Until(next))
		s.mu.Lock()
		if s.engine != e {
			// Close or new keys freed the engine and the rest of the frame.
			return errInterrupted
		}
		if current := s.net.current.Load(); current != nil {
			r = current
		}
	}
}
