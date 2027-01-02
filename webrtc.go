package kvm

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jetkvm/kvm/internal/diagnostics"
	"github.com/jetkvm/kvm/internal/hidrpc"
	"github.com/jetkvm/kvm/internal/logging"
	"github.com/jetkvm/kvm/internal/osservices"
	"github.com/jetkvm/kvm/internal/playoutdelay"
	"github.com/jetkvm/kvm/internal/rtpclock"
	"github.com/jetkvm/kvm/internal/sync"
	"github.com/jetkvm/kvm/internal/usbgadget"
	"github.com/jetkvm/kvm/internal/videosend"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/gin-gonic/gin"
	"github.com/pion/dtls/v3"
	"github.com/pion/ice/v4"
	"github.com/pion/interceptor"
	"github.com/pion/rtcp"
	"github.com/pion/webrtc/v4"
	"github.com/rs/zerolog"
)

type Session struct {
	peerConnection           *webrtc.PeerConnection
	VideoTrack               *webrtc.TrackLocalStaticSample
	videoSender              *videosend.Sender
	videoPlayout             *playoutdelay.Factory
	videoPlayoutMax10ms      uint8
	AudioTrack               *webrtc.TrackLocalStaticSample
	ControlChannel           *webrtc.DataChannel
	RPCChannel               *webrtc.DataChannel
	HidChannel               *webrtc.DataChannel
	shouldUmountVirtualMedia bool

	rpcQueue chan webrtc.DataChannelMessage

	hidRPCAvailable          bool
	lastKeepAliveArrivalTime time.Time  // Track when last keep-alive packet arrived
	lastTimerResetTime       time.Time  // Track when auto-release timer was last reset
	keepAliveJitterLock      sync.Mutex // Protect jitter compensation timing state
	hidQueue                 []chan hidQueueMessage

	keysDownStateQueue chan usbgadget.KeysDownState
	done               chan struct{}
	closeOnce          sync.Once

	inputMu      sync.RWMutex
	inputRetired bool

	paste *pasteRun

	codecMimeType string

	local         bool
	throughTunnel bool
	signaling     *websocket.Conn

	signalMu       sync.Mutex
	signal         func(message any) error
	answered       bool
	heldCandidates []webrtc.ICECandidateInit

	videoClockMu sync.Mutex
	videoClock   rtpclock.Clock
	videoSource  videoClockSource
	videoElapsed time.Duration
	videoReady   bool
	videoStarted bool
	videoSkipped int

	earlyVideo     []earlyVideoFrame
	earlyVideoSize int

	videoFeedback videoFeedback
}

type videoClockSource int

const (
	videoClockHardware videoClockSource = iota
	videoClockService
)

// writeVideoFrame writes one frame with the capture time of its source. The
// hardware capture and service video have different capture clocks, so the
// first frame after a change of source moves the RTP clock by one nominal
// frame.
func (s *Session) writeVideoFrame(source videoClockSource, frame []byte, pts time.Duration) (timestamp uint32, sent bool, err error) {
	s.videoClockMu.Lock()
	defer s.videoClockMu.Unlock()

	step := s.videoClock.Advance(pts)
	if source != s.videoSource {
		s.videoSource = source
		// Only service video answers an overrun with a keyframe.
		s.videoSender.LimitResends(source == videoClockService)
		if source == videoClockHardware {
			hardwareKeyframes.request()
		}
		if step > 0 {
			step = rtpclock.RestartStep
		}
	}
	s.videoElapsed += step
	if !s.videoStarted {
		s.queueEarlyVideo(frame)
		return s.sendEarlyVideoLocked()
	}
	return s.videoSender.WriteFrame(s.VideoTrack, frame, s.videoElapsed)
}

type earlyVideoFrame struct {
	data    []byte
	elapsed time.Duration
}

const (
	earlyVideoLimit   = 1 << 20
	videoStartTimeout = 100 * time.Millisecond
)

func (s *Session) queueEarlyVideo(frame []byte) {
	codec := osservices.CodecH264
	if s.codecMimeType == webrtc.MimeTypeH265 {
		codec = osservices.CodecH265
	}
	if osservices.AnnexBIsKeyframe(codec, frame) {
		s.earlyVideo, s.earlyVideoSize = nil, 0
	} else if s.earlyVideoSize+len(frame) > earlyVideoLimit {
		s.earlyVideo, s.earlyVideoSize = nil, 0
		requestVideoKeyframe()
		return
	} else if len(s.earlyVideo) == 0 {
		s.skipVideoFrame()
		return
	}
	s.earlyVideo = append(s.earlyVideo, earlyVideoFrame{bytes.Clone(frame), s.videoElapsed})
	s.earlyVideoSize += len(frame)
}

func (s *Session) startVideo() {
	s.videoClockMu.Lock()
	defer s.videoClockMu.Unlock()
	if s.videoReady || s.isClosed() {
		return
	}
	s.videoReady = true
	if len(s.earlyVideo) == 0 {
		requestVideoKeyframe()
	}
	if _, _, err := s.sendEarlyVideoLocked(); err != nil {
		webrtcLogger.Warn().Err(err).Msg("failed to send the first video frames")
	}
}

func (s *Session) sendEarlyVideoLocked() (timestamp uint32, sent bool, err error) {
	for s.videoReady && len(s.earlyVideo) > 0 {
		frame := s.earlyVideo[0]
		timestamp, sent, err = s.videoSender.WriteFrame(s.VideoTrack, frame.data, frame.elapsed)
		if err != nil {
			s.earlyVideo, s.earlyVideoSize = nil, 0
			requestVideoKeyframe()
		}
		if !sent {
			return timestamp, false, err
		}
		s.earlyVideo = s.earlyVideo[1:]
		s.videoStarted = len(s.earlyVideo) == 0
	}
	return timestamp, sent, err
}

func (s *Session) skipVideoFrame() {
	if !s.videoSender.Connected() {
		return
	}
	if s.videoSkipped++; s.videoSkipped%keyframeRetryFrames == 0 {
		requestVideoKeyframe()
	}
}

var (
	actionSessions      int = 0
	activeSessionsMutex     = &sync.Mutex{}
	videoViewers        atomic.Int32
)

func incrActiveSessions() int {
	activeSessionsMutex.Lock()
	actionSessions++
	n := actionSessions
	activeSessionsMutex.Unlock()
	if n == 1 {
		vncSyncCoexistence()
	}
	return n
}

func decrActiveSessions() int {
	activeSessionsMutex.Lock()
	actionSessions--
	n := actionSessions
	activeSessionsMutex.Unlock()
	if n == 0 {
		vncSyncCoexistence()
	}
	return n
}

func getActiveSessions() int {
	activeSessionsMutex.Lock()
	defer activeSessionsMutex.Unlock()

	return actionSessions
}

// GetDiagnosticsInfo returns WebRTC diagnostic info for the diagnostics package.
func (s *Session) GetDiagnosticsInfo() diagnostics.SessionInfo {
	info := diagnostics.SessionInfo{
		HasCurrentSession: true,
	}

	if s.peerConnection != nil {
		pc := s.peerConnection
		info.ICEConnectionState = pc.ICEConnectionState().String()
		info.SignalingState = pc.SignalingState().String()
		info.ConnectionState = pc.ConnectionState().String()

		var channels []diagnostics.DataChannelInfo
		if s.ControlChannel != nil {
			channels = append(channels, diagnostics.DataChannelInfo{
				Label: s.ControlChannel.Label(),
				State: s.ControlChannel.ReadyState().String(),
			})
		}
		if s.RPCChannel != nil {
			channels = append(channels, diagnostics.DataChannelInfo{
				Label: s.RPCChannel.Label(),
				State: s.RPCChannel.ReadyState().String(),
			})
		}
		if s.HidChannel != nil {
			channels = append(channels, diagnostics.DataChannelInfo{
				Label: s.HidChannel.Label(),
				State: s.HidChannel.ReadyState().String(),
			})
		}
		info.DataChannels = channels
	}

	return info
}

func (s *Session) resetKeepAliveTime() {
	s.keepAliveJitterLock.Lock()
	defer s.keepAliveJitterLock.Unlock()
	s.lastKeepAliveArrivalTime = time.Time{} // Reset keep-alive timing tracking
	s.lastTimerResetTime = time.Time{}       // Reset auto-release timer tracking
}

type hidQueueMessage struct {
	webrtc.DataChannelMessage
	channel   string
	admission uint64
	paste     *pasteRun
}

type SessionConfig struct {
	ICEServers    []string
	LocalIP       string
	IsCloud       bool
	ThroughTunnel bool
	ws            *websocket.Conn
	Logger        *zerolog.Logger
	MDNSMode      string
	// VideoPlayoutMaxMs is the maximum playout delay the browser asks for.
	VideoPlayoutMaxMs uint8
}

// negotiateAudioCodec returns the audio MIME type to use, or "" if the browser
// offer advertises no supported audio codec.
func negotiateAudioCodec(offerSDP string) string {
	upper := strings.ToUpper(offerSDP)
	switch {
	case strings.Contains(upper, "G722/8000"):
		return webrtc.MimeTypeG722
	case strings.Contains(upper, "PCMU/8000"):
		return webrtc.MimeTypePCMU
	}
	return ""
}

// attachAudioTrack adds an outgoing audio track when the browser advertised a
// codec we support. No-op otherwise; the SDP answer just leaves the audio
// m-line inactive. The track carries samples only while audio is enabled.
func (s *Session) attachAudioTrack(offerSDP string) error {
	audioMime := negotiateAudioCodec(offerSDP)
	if audioMime == "" {
		webrtcLogger.Warn().Msg("browser offer has no supported audio codec; audio disabled")
		return nil
	}
	track, err := webrtc.NewTrackLocalStaticSample(
		webrtc.RTPCodecCapability{MimeType: audioMime, ClockRate: 8000}, "audio", "kvm")
	if err != nil {
		return err
	}
	sender, err := s.peerConnection.AddTrack(track)
	if err != nil {
		return err
	}
	s.AudioTrack = track
	webrtcLogger.Info().Str("codec", audioMime).Msg("audio track added")
	go drainRTCP(sender, nil)
	return nil
}

var dtlsCipherSuites = []dtls.CipherSuiteID{
	dtls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256,
	dtls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256,
	dtls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256,
	dtls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
	dtls.TLS_ECDHE_ECDSA_WITH_AES_256_CBC_SHA,
	dtls.TLS_ECDHE_RSA_WITH_AES_256_CBC_SHA,
	dtls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,
	dtls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
}

var decodableAudioCodecs = []webrtc.RTPCodecParameters{
	{RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeG722, ClockRate: 8000}, PayloadType: 9},
	{RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypePCMU, ClockRate: 8000}, PayloadType: 0},
}

func preferDecodableAudioCodecs(pc *webrtc.PeerConnection) {
	for _, t := range pc.GetTransceivers() {
		if t.Kind() != webrtc.RTPCodecTypeAudio {
			continue
		}
		if err := t.SetCodecPreferences(decodableAudioCodecs); err != nil {
			webrtcLogger.Warn().Err(err).Msg("failed to limit the audio codecs to the ones the device decodes")
		}
	}
}

// drainRTCP reads the RTCP packets of a sender: keyframe requests, and the
// receiver's view of the route for feedback. Required for NACK handling on
// outgoing tracks; the sender stops on connection close.
func drainRTCP(sender *webrtc.RTPSender, feedback *videoFeedback) {
	buf := make([]byte, 1500)
	for {
		n, _, err := sender.Read(buf)
		if err != nil {
			return
		}
		if packets, err := rtcp.Unmarshal(buf[:n]); err == nil {
			for _, packet := range packets {
				switch packet.(type) {
				case *rtcp.PictureLossIndication, *rtcp.FullIntraRequest:
					requestVideoKeyframe()
				default:
					if feedback != nil {
						feedback.handle(packet)
					}
				}
			}
		}
	}
}

// resolveCodec picks the video codec based on user preference and browser support.
// Always validates against the browser's SDP offer to prevent negotiation failure.
func resolveCodec(offerSDP string) string {
	upperSDP := strings.ToUpper(offerSDP)
	browserSupportsH265 := strings.Contains(upperSDP, "H265")
	if !browserSupportsH265 && !strings.Contains(upperSDP, "H264") {
		return ""
	}

	// An OS Services sender that shows video without H.265 decides.
	if osServicesPrefersH264() {
		return webrtc.MimeTypeH264
	}
	// A recording runs the encoder in H.264 and a running encoder cannot switch
	// codec, so a viewer that connects meanwhile gets H.264 too.
	if captureHoldsVideo() {
		return webrtc.MimeTypeH264
	}

	switch config.VideoCodecPreference {
	case "h265":
		if browserSupportsH265 {
			return webrtc.MimeTypeH265
		}
		logger.Warn().Msg("H.265 preferred but browser does not support it, falling back to H.264")
		return webrtc.MimeTypeH264
	case "h264":
		return webrtc.MimeTypeH264
	default: // "auto" or ""
		if browserSupportsH265 {
			return webrtc.MimeTypeH265
		}
		return webrtc.MimeTypeH264
	}
}

func (s *Session) ExchangeOffer(offerStr string) (string, error) {
	b, err := base64.StdEncoding.DecodeString(offerStr)
	if err != nil {
		return "", err
	}
	offer := webrtc.SessionDescription{}
	err = json.Unmarshal(b, &offer)
	if err != nil {
		return "", err
	}

	if captureHoldsVideo() && !strings.Contains(strings.ToUpper(offer.SDP), "H264") {
		// The encoder is running in H.264 for a recording and cannot switch.
		return "", errors.New("a recording is in progress and needs H.264, which this browser does not offer; try again when it ends")
	}
	codec := resolveCodec(offer.SDP)
	s.codecMimeType = codec

	if codec != "" {
		s.VideoTrack, err = webrtc.NewTrackLocalStaticSample(
			webrtc.RTPCodecCapability{MimeType: codec}, "video", "kvm")
		if err != nil {
			return "", err
		}

		rtpSender, err := s.peerConnection.AddTrack(s.VideoTrack)
		if err != nil {
			return "", err
		}

		if encodings := rtpSender.GetParameters().Encodings; len(encodings) > 0 {
			s.videoFeedback.ssrc = uint32(encodings[0].SSRC)
		}
		go drainRTCP(rtpSender, &s.videoFeedback)
	}

	if err := s.attachAudioTrack(offer.SDP); err != nil {
		return "", err
	}

	// Set the remote SessionDescription
	if err = s.peerConnection.SetRemoteDescription(offer); err != nil {
		return "", err
	}
	preferDecodableAudioCodecs(s.peerConnection)

	if codec == "" {
		webrtcLogger.Warn().Msg("browser offer has no H.264 or H.265; session has no video")
		for _, transceiver := range s.peerConnection.GetTransceivers() {
			if transceiver.Kind() != webrtc.RTPCodecTypeVideo {
				continue
			}
			if err := transceiver.Stop(); err != nil {
				return "", err
			}
		}
	}

	// Create answer
	answer, err := s.peerConnection.CreateAnswer(nil)
	if err != nil {
		return "", err
	}

	// Sets the LocalDescription, and starts our UDP listeners
	if err = s.peerConnection.SetLocalDescription(answer); err != nil {
		return "", err
	}

	localDescription, err := json.Marshal(s.peerConnection.LocalDescription())
	if err != nil {
		return "", err
	}

	return base64.StdEncoding.EncodeToString(localDescription), nil
}

func (s *Session) initQueues() {
	s.hidQueue = make([]chan hidQueueMessage, 0)
	for i := 0; i < 4; i++ {
		s.hidQueue = append(s.hidQueue, make(chan hidQueueMessage, 256))
	}
}

func (s *Session) handleHidQueue(queue <-chan hidQueueMessage) {
	for {
		select {
		case <-s.done:
			return
		default:
		}

		select {
		case <-s.done:
			return
		case msg := <-queue:
			onHidMessage(msg, s)
		}
	}
}

func (s *Session) enqueueHidMessage(queueIndex int, msg hidQueueMessage) bool {
	if s == nil || s.isClosed() {
		return false
	}

	if queueIndex >= len(s.hidQueue) || queueIndex < 0 {
		return false
	}

	queue := s.hidQueue[queueIndex]
	if queue == nil {
		return false
	}

	select {
	case queue <- msg:
		return true
	case <-s.done:
		return false
	}
}

const keysDownStateQueueSize = 64

func (s *Session) initKeysDownStateQueue() {
	// serialise outbound key state reports so unreliable links can't stall input handling
	queue := make(chan usbgadget.KeysDownState, keysDownStateQueueSize)
	s.keysDownStateQueue = queue
	go s.handleKeysDownStateQueue(queue)
}

func (s *Session) handleKeysDownStateQueue(queue <-chan usbgadget.KeysDownState) {
	for {
		select {
		case <-s.done:
			return
		default:
		}

		select {
		case <-s.done:
			return
		case state := <-queue:
			s.reportHidRPCKeysDownState(state)
		}
	}
}

func (s *Session) enqueueKeysDownState(state usbgadget.KeysDownState) {
	if s == nil || s.isClosed() {
		return
	}

	if s.keysDownStateQueue == nil {
		return
	}

	select {
	case s.keysDownStateQueue <- state:
	default:
		hidRPCLogger.Warn().Msg("dropping keys down state update; queue full")
	}
}

func (s *Session) enqueueRPCMessage(msg webrtc.DataChannelMessage) bool {
	if s == nil || s.rpcQueue == nil || s.isClosed() {
		return false
	}

	select {
	case s.rpcQueue <- msg:
		return true
	case <-s.done:
		return false
	}
}

func (s *Session) isClosed() bool {
	select {
	case <-s.done:
		return true
	default:
		return false
	}
}

func (s *Session) close() {
	s.retireInput()
	s.closeOnce.Do(func() {
		close(s.done)
	})
}

func (s *Session) ended() bool {
	select {
	case <-s.done:
		return true
	default:
		return false
	}
}

func (s *Session) sendAnswer(sd string) error {
	s.signalMu.Lock()
	defer s.signalMu.Unlock()
	held := s.heldCandidates
	s.heldCandidates = nil
	if s.signal == nil || s.ended() {
		return nil
	}
	s.answered = true
	if err := s.signal(gin.H{"type": "answer", "data": sd}); err != nil {
		return err
	}
	for _, candidate := range held {
		if err := s.signal(gin.H{"type": "new-ice-candidate", "data": candidate}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Session) sendCandidate(candidate webrtc.ICECandidateInit) error {
	s.signalMu.Lock()
	defer s.signalMu.Unlock()
	if s.signal == nil || s.ended() {
		return nil
	}
	if !s.answered {
		s.heldCandidates = append(s.heldCandidates, candidate)
		return nil
	}
	return s.signal(gin.H{"type": "new-ice-candidate", "data": candidate})
}

func getOnHidMessageHandler(session *Session, scopedLogger *zerolog.Logger, channel string) func(msg webrtc.DataChannelMessage) {
	return func(msg webrtc.DataChannelMessage) {
		if msg.IsString {
			scopedLogger.Warn().Str("channel", channel).Int("length", len(msg.Data)).Msg("received string data in HID RPC message handler")
			return
		}

		if len(msg.Data) < 1 {
			scopedLogger.Warn().Str("channel", channel).Int("length", len(msg.Data)).Msg("received empty data in HID RPC message handler")
			return
		}

		if scopedLogger.GetLevel() <= zerolog.TraceLevel {
			scopedLogger.Trace().Str("channel", channel).Int("length", len(msg.Data)).Bytes("data", msg.Data).Msg("received data in HID RPC message handler")
		}

		if hidMessageCountsAsLocalAuthActivity(hidrpc.MessageType(msg.Data[0])) {
			session.recordLocalAuthActivity()
		}

		// Cancel before admitting the next message on this ordered channel.
		// A separate worker can process a late cancel after the old macro has
		// finished and its replacement has started, canceling the replacement.
		if hidrpc.MessageType(msg.Data[0]) == hidrpc.TypeCancelKeyboardMacroReport {
			if session.acceptsInput() {
				rpcCancelKeyboardMacro()
			}
			return
		}

		if hidrpc.MessageType(msg.Data[0]) == hidrpc.TypeTypeText && len(msg.Data) > 1 && msg.Data[1]&hidrpc.TypeTextPaste != 0 {
			receivePastePiece(session, msg.Data)
			return
		}

		// Enqueue to ensure ordered processing
		queueIndex := hidrpc.GetQueueIndex(hidrpc.MessageType(msg.Data[0]))
		if queueIndex >= len(session.hidQueue) || queueIndex < 0 {
			scopedLogger.Warn().Str("channel", channel).Int("length", len(msg.Data)).Int("queueIndex", queueIndex).Msg("received data in HID RPC message handler, but queue index not found")
			queueIndex = 3
		}

		if ok := session.enqueueHidMessage(queueIndex, hidQueueMessage{
			DataChannelMessage: msg,
			channel:            channel,
			admission:          keyboardAdmission.Load(),
		}); !ok {
			scopedLogger.Warn().Str("channel", channel).Int("length", len(msg.Data)).Int("queueIndex", queueIndex).Msg("received data in HID RPC message handler, but queue is nil")
			return
		}
	}
}

var nextCertificate = make(chan *webrtc.Certificate, 1)

const certificateDelay = 3 * time.Second

func sessionCertificate() (*webrtc.Certificate, error) {
	time.AfterFunc(certificateDelay, prepareCertificate)
	select {
	case certificate := <-nextCertificate:
		if time.Now().Before(certificate.Expires()) {
			return certificate, nil
		}
	default:
	}
	return generateCertificate()
}

func prepareCertificate() {
	certificate, err := generateCertificate()
	if err != nil {
		return
	}
	select {
	case nextCertificate <- certificate:
	default:
	}
}

func generateCertificate() (*webrtc.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	return webrtc.GenerateCertificate(key)
}

func newSession(config SessionConfig) (*Session, error) {
	webrtcSettingEngine := webrtc.SettingEngine{
		LoggerFactory: logging.GetPionDefaultLoggerFactory(),
	}
	webrtcSettingEngine.SetDTLSCipherSuites(dtlsCipherSuites...)

	if config.MDNSMode != "" && config.MDNSMode != "disabled" {
		webrtcSettingEngine.SetICEMulticastDNSMode(ice.MulticastDNSModeQueryOnly)
	} else {
		webrtcSettingEngine.SetICEMulticastDNSMode(ice.MulticastDNSModeDisabled)
	}

	iceServer := webrtc.ICEServer{}

	var scopedLogger *zerolog.Logger
	if config.Logger != nil {
		l := config.Logger.With().Str("component", "webrtc").Logger()
		scopedLogger = &l
	} else {
		scopedLogger = webrtcLogger
	}

	if config.IsCloud {
		if config.ICEServers == nil {
			scopedLogger.Info().Msg("ICE Servers not provided by cloud")
		} else {
			iceServer.URLs = config.ICEServers
			scopedLogger.Info().Interface("iceServers", iceServer.URLs).Msg("Using ICE Servers provided by cloud")
		}
	}

	if config.LocalIP == "" || net.ParseIP(config.LocalIP) == nil {
		scopedLogger.Info().Str("localIP", config.LocalIP).Msg("Local IP address not provided or invalid, won't set ICEAddressRewriteRules")
	} else {
		err := webrtcSettingEngine.SetICEAddressRewriteRules(
			webrtc.ICEAddressRewriteRule{
				CIDR:            "0.0.0.0/0",
				External:        []string{config.LocalIP},
				Mode:            webrtc.ICEAddressRewriteAppend,
				AsCandidateType: webrtc.ICECandidateTypeSrflx,
			},
		)
		if err != nil {
			scopedLogger.Warn().Err(err).Str("localIP", config.LocalIP).Msg("Failed to set ICEAddressRewriteRules")
		} else {
			scopedLogger.Info().Str("localIP", config.LocalIP).Msg("Set ICEAddressRewriteRules for local IP")
		}
	}

	mediaEngine := &webrtc.MediaEngine{}
	if err := mediaEngine.RegisterDefaultCodecs(); err != nil {
		scopedLogger.Warn().Err(err).Msg("Failed to register default codecs")
		return nil, err
	}
	// Negotiate the playout-delay RTP header extension on both audio and
	// video. The interceptor below stamps min=max=0, or the low
	// maximum that the browser asked for, on every outgoing packet so
	// Chrome's receive-side jitter buffer can't ratchet upward.
	// Audio is registered too because Chrome's AV-sync layer pulls video
	// up to whatever the audio jitter buffer is — pinning video alone
	// isn't enough when the USB UAC1 capture path has any inherent
	// latency.
	for _, kind := range []webrtc.RTPCodecType{webrtc.RTPCodecTypeVideo, webrtc.RTPCodecTypeAudio} {
		if err := mediaEngine.RegisterHeaderExtension(
			webrtc.RTPHeaderExtensionCapability{URI: playoutdelay.URI},
			kind,
		); err != nil {
			scopedLogger.Warn().Err(err).Msg("Failed to register playout-delay header extension")
			return nil, err
		}
	}
	if err := mediaEngine.RegisterHeaderExtension(
		webrtc.RTPHeaderExtensionCapability{URI: videosend.AbsSendTimeURI},
		webrtc.RTPCodecTypeVideo,
	); err != nil {
		scopedLogger.Warn().Err(err).Msg("Failed to register abs-send-time header extension")
		return nil, err
	}
	interceptorRegistry := &interceptor.Registry{}
	if err := webrtc.RegisterDefaultInterceptors(mediaEngine, interceptorRegistry); err != nil {
		scopedLogger.Warn().Err(err).Msg("Failed to register default interceptors")
		return nil, err
	}
	playout := playoutdelay.New(config.VideoPlayoutMaxMs / 10)
	interceptorRegistry.Add(playout)
	videoSender, err := videosend.New(playout)
	if err != nil {
		scopedLogger.Warn().Err(err).Msg("Failed to create the video sender")
		return nil, err
	}
	if err := videoSender.Configure(&webrtcSettingEngine, interceptorRegistry); err != nil {
		scopedLogger.Warn().Err(err).Msg("Failed to configure the video sender")
		return nil, err
	}
	webrtcSettingEngine.SetDTLSInsecureSkipHelloVerify(true)

	api := webrtc.NewAPI(
		webrtc.WithSettingEngine(webrtcSettingEngine),
		webrtc.WithMediaEngine(mediaEngine),
		webrtc.WithInterceptorRegistry(interceptorRegistry),
	)
	certificate, err := sessionCertificate()
	if err != nil {
		scopedLogger.Warn().Err(err).Msg("Failed to create the session certificate")
		return nil, err
	}
	peerConnection, err := api.NewPeerConnection(webrtc.Configuration{
		ICEServers:   []webrtc.ICEServer{iceServer},
		Certificates: []webrtc.Certificate{*certificate},
	})
	if err != nil {
		scopedLogger.Warn().Err(err).Msg("Failed to create PeerConnection")
		return nil, err
	}

	videoSender.Watch(peerConnection)

	session := &Session{
		peerConnection:      peerConnection,
		videoSender:         videoSender,
		videoPlayout:        playout,
		videoPlayoutMax10ms: config.VideoPlayoutMaxMs / 10,
		done:                make(chan struct{}),
		rpcQueue:            make(chan webrtc.DataChannelMessage, 256),
	}
	if !config.IsCloud {
		session.local = true
		session.throughTunnel = config.ThroughTunnel
	}
	if config.ws != nil {
		session.signaling = config.ws
		session.signal = func(message any) error {
			return wsjson.Write(context.Background(), config.ws, message)
		}
	}
	session.initQueues()
	session.initKeysDownStateQueue()

	rpcQueue := session.rpcQueue
	go func() {
		for {
			select {
			case <-session.done:
				return
			default:
			}

			select {
			case <-session.done:
				return
			case msg := <-rpcQueue:
				// TODO: only use goroutine if the task is asynchronous
				go onRPCMessage(msg, session)
			}
		}
	}()

	for _, queue := range session.hidQueue {
		go session.handleHidQueue(queue)
	}

	peerConnection.OnDataChannel(func(d *webrtc.DataChannel) {
		defer func() {
			if r := recover(); r != nil {
				scopedLogger.Error().Interface("error", r).Msg("Recovered from panic in DataChannel handler")
			}
		}()

		go session.startVideo()
		scopedLogger.Info().Str("label", d.Label()).Uint16("id", *d.ID()).Msg("New DataChannel")

		switch d.Label() {
		case "hidrpc":
			session.HidChannel = d
			d.OnMessage(getOnHidMessageHandler(session, scopedLogger, "hidrpc"))
		// we won't send anything over the unreliable channels
		case "hidrpc-unreliable-ordered":
			d.OnMessage(getOnHidMessageHandler(session, scopedLogger, "hidrpc-unreliable-ordered"))
		case "hidrpc-unreliable-nonordered":
			d.OnMessage(getOnHidMessageHandler(session, scopedLogger, "hidrpc-unreliable-nonordered"))
		case "rpc":
			session.RPCChannel = d
			d.OnMessage(func(msg webrtc.DataChannelMessage) {
				// Enqueue to ensure ordered processing
				session.enqueueRPCMessage(msg)
			})
			// Wait for channel to be open before sending initial state
			d.OnOpen(func() {
				go reportLocalVersionAndCapabilities(session)
				triggerOTAStateUpdate(otaState.ToRPCState())
				triggerVideoStateUpdate()
				triggerUSBStateUpdate()
				notifyFailsafeMode(session)
			})
		case "terminal":
			handleTerminalChannel(d)
		case "serial":
			handleSerialChannel(d)
		case "cdcacm":
			handleCDCACMChannel(d)
		case osservices.TerminalChannelLabel:
			handleGuestTerminalChannel(d)
		case cameraChannelLabel:
			handleCameraChannel(d)
		default:
			if strings.HasPrefix(d.Label(), uploadIdPrefix) {
				go handleUploadChannel(d)
			} else if strings.HasPrefix(d.Label(), osservices.FileChannelPrefix) {
				handleGuestFileChannel(d)
			}
		}
	})

	peerConnection.OnTrack(func(track *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		if track.Kind() == webrtc.RTPCodecTypeAudio {
			go receiveMicrophone(track)
		}
	})

	var isConnected bool

	peerConnection.OnICECandidate(func(candidate *webrtc.ICECandidate) {
		scopedLogger.Info().Interface("candidate", candidate).Msg("WebRTC peerConnection has a new ICE candidate")
		if candidate != nil {
			if err := session.sendCandidate(candidate.ToJSON()); err != nil {
				scopedLogger.Warn().Err(err).Msg("failed to write new-ice-candidate to WebRTC signaling channel")
			}
		}
	})

	peerConnection.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		if state == webrtc.PeerConnectionStateConnected {
			time.AfterFunc(videoStartTimeout, session.startVideo)
		}
	})

	peerConnection.OnICEConnectionStateChange(func(connectionState webrtc.ICEConnectionState) {
		scopedLogger.Info().Str("connectionState", connectionState.String()).Msg("ICE Connection State has changed")
		if connectionState == webrtc.ICEConnectionStateConnected {
			if !isConnected {
				isConnected = true
				if session.VideoTrack != nil {
					videoViewers.Add(1)
				}
				onActiveSessionsChanged()
				if incrActiveSessions() == 1 {
					onFirstSessionConnected(session)
				}
				onSessionConnected(session)
				if mqttManager != nil {
					mqttManager.publishSessionsState()
				}
			}
		}
		//state changes on closing browser tab disconnected->failed, we need to manually close it
		if connectionState == webrtc.ICEConnectionStateDisconnected ||
			connectionState == webrtc.ICEConnectionStateFailed {
			scopedLogger.Debug().Str("state", connectionState.String()).Msg("ICE connection lost, closing peerConnection")
			_ = peerConnection.Close()
		}
		if connectionState == webrtc.ICEConnectionStateClosed {
			scopedLogger.Debug().Msg("ICE Connection State is closed, unmounting virtual media")
			endSessionInput(session)
			session.close()
			releaseVideoPause(session)

			// Release audio capture if this session owned it; otherwise the
			// goroutine would keep writing samples to a now-dead track.
			stopAudioIfOwner(session.AudioTrack)

			if session.shouldUmountVirtualMedia {
				if err := rpcUnmountImage(); err != nil {
					scopedLogger.Warn().Err(err).Msg("unmount image failed on connection close")
				}
			}
			if isConnected {
				isConnected = false
				if session.VideoTrack != nil {
					videoViewers.Add(-1)
				}
				onActiveSessionsChanged()
				if decrActiveSessions() == 0 {
					scopedLogger.Info().Msg("last session disconnected, stopping video stream")
					onLastSessionDisconnected()
				}
				if mqttManager != nil {
					mqttManager.publishSessionsState()
				}
			}
		}
	})
	return session, nil
}

func onActiveSessionsChanged() {
	notifyFailsafeMode(currentSession)
	requestDisplayUpdate(false, "active_sessions_changed")
}

// onFirstSessionConnected runs once on the 0→1 active-session edge. Video
// capture is a shared pipeline; starting it again on a handoff connect (count
// 1→2) would issue redundant native start calls and re-run the sleep-mode
// re-lock wait while video is already streaming.
func sessionVideoCodecType(session *Session) int {
	if session.codecMimeType == webrtc.MimeTypeH265 {
		return 1
	}
	return 0
}

func startNativeVideoForSession(session *Session) {
	videoPauseMu.Lock()
	defer videoPauseMu.Unlock()
	startNativeVideoLocked(session)
}

// startNativeVideoLocked starts the pipeline unless a pause is held. The
// caller holds videoPauseMu.
func startNativeVideoLocked(session *Session) {
	if videoPausedBy != nil || osServicesOwnsVideo() {
		return
	}
	if captureHoldsVideo() && sessionVideoCodecType(session) != videoCodecH264 {
		// A recording holds the encoder in H.264 and a codec switch would
		// corrupt it. A viewer that negotiated another codec gets it when the
		// recording ends (settleVideoLocked). A viewer using H.264 is not held
		// back: its start is a no-op while the encoder runs, and it is needed
		// when the viewer's own pause has cleared during the recording.
		return
	}
	setNativeVideoCodecLocked(sessionVideoCodecType(session))
	_ = nativeInstance.VideoStart()
}

// stopNativeVideo stops the pipeline under the pause lock so it cannot
// interleave with a resume that is starting it.
func stopNativeVideo() {
	videoPauseMu.Lock()
	defer videoPauseMu.Unlock()
	if captureHoldsVideo() {
		return // a recording is using the pipeline and stops it when done
	}
	_ = nativeInstance.VideoStop()
}

// releaseVideoPause drops a pause held by a closing session and restarts video
// for the session that replaced it, if any.
func releaseVideoPause(session *Session) {
	videoPauseMu.Lock()
	defer videoPauseMu.Unlock()
	if videoPausedBy != session {
		return
	}
	videoPausedBy = nil
	if currentSession != nil && currentSession != session {
		startNativeVideoLocked(currentSession)
	} else if vncVideoHeld.Load() {
		startVNCVideoLocked()
	}
}

func prepareVideo(session *Session) {
	if session.VideoTrack == nil {
		return
	}
	videoPauseMu.Lock()
	if activeSession() == session {
		if getActiveSessions() > 0 {
			if int(nativeVideoCodec.Load()) != sessionVideoCodecType(session) {
				startNativeVideoLocked(session)
			}
		} else if !vncVideoHeld.Load() {
			stopVideoSleepModeTicker()
			_ = setHostDisplayAdvertised(true, "session_connecting", false)
			startNativeVideoLocked(session)
			stopVideoWhenIdle()
		}
	}
	videoPauseMu.Unlock()
	requestVideoKeyframe()
}

const videoIdleHold = 10 * time.Second

var videoIdleTimer *time.Timer

func stopVideoWhenIdle() {
	if videoIdleTimer != nil {
		videoIdleTimer.Stop()
	}
	var timer *time.Timer
	timer = time.AfterFunc(videoIdleHold, func() {
		screenshotMu.Lock()
		defer screenshotMu.Unlock()
		videoPauseMu.Lock()
		defer videoPauseMu.Unlock()
		if videoIdleTimer != timer {
			return
		}
		videoIdleTimer = nil
		releaseVideoLocked("video_idle")
	})
	videoIdleTimer = timer
}

func releaseVideo(reason string) {
	screenshotMu.Lock()
	defer screenshotMu.Unlock()
	videoPauseMu.Lock()
	defer videoPauseMu.Unlock()
	releaseVideoLocked(reason)
}

func releaseVideoLocked(reason string) {
	if !screenshotUntil.IsZero() || videoIdleTimer != nil || vncVideoHeld.Load() ||
		captureHoldsVideo() || (getActiveSessions() > 0 && videoPausedBy == nil) {
		return
	}
	_ = nativeInstance.VideoStop()
	if getActiveSessions() == 0 {
		_ = applyHostDisplayAdvertisement(reason)
		startVideoSleepModeTicker()
	}
}

func onFirstSessionConnected(session *Session) {
	stopVideoSleepModeTicker()
	_ = setHostDisplayAdvertised(true, "first_session_connected", false)
	videoPauseMu.Lock()
	defer videoPauseMu.Unlock()
	if current := activeSession(); current != nil {
		session = current
	}
	startNativeVideoLocked(session)
}

// onSessionConnected runs per session when ICE reaches Connected. Uses the
// session parameter directly rather than the currentSession global — that
// global is assigned by the caller AFTER ExchangeOffer returns, and ICE
// connected can fire before then, racing the assignment.
func onSessionConnected(session *Session) {
	notifyFailsafeMode(session)
	go osServicesBrowserChanged(session)
	if session.AudioTrack != nil && effectiveAudioEnabled() {
		startAudio(session.AudioTrack)
	}
}

func onLastSessionDisconnected() {
	// Safety net: ensure all keys are released when the last session disconnects
	_ = rpcKeyboardReport(0, keyboardClearStateKeys)
	// The closing session already released its own audio capture. A replacement
	// may have connected since the zero-session decision, so do not stop its audio.
	videoPauseMu.Lock()
	if vncVideoHeld.Load() {
		// A replacement session that connected after the zero-session decision
		// owns the video and has set its own codec.
		if getActiveSessions() == 0 {
			startVNCVideoLocked()
		}
		videoPauseMu.Unlock()
		return
	}
	// The same holds without a viewer: the video of a replacement session
	// must keep running.
	if getActiveSessions() == 0 {
		stopVideoWhenIdle()
	}
	videoPauseMu.Unlock()
}
