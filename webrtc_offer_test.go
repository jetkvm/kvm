package kvm

import (
	"encoding/base64"
	"encoding/json"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/jetkvm/kvm/internal/native"
	"github.com/jetkvm/kvm/internal/osservices"
	"github.com/jetkvm/kvm/internal/osservices/ffs"
	"github.com/jetkvm/kvm/internal/playoutdelay"
	"github.com/jetkvm/kvm/internal/usbgadget"
	"github.com/jetkvm/kvm/internal/videosend"
	"github.com/pion/webrtc/v4"
)

type sessionVideoNative struct {
	native.EmptyNativeInterface
	mu         sync.Mutex
	calls      []string
	keyframeAt time.Time
}

func (n *sessionVideoNative) record(call string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.calls = append(n.calls, call)
}

func (n *sessionVideoNative) VideoSetCodecType(codecType int) error {
	n.record("set-codec:" + strconv.Itoa(codecType))
	return nil
}

func (n *sessionVideoNative) VideoStart() error {
	n.record("start")
	return nil
}

func (n *sessionVideoNative) VideoStop() error {
	n.record("stop")
	return nil
}

func (n *sessionVideoNative) VideoRequestKeyframe() error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.keyframeAt = time.Now()
	return nil
}

func (n *sessionVideoNative) sentKeyframeSince(since time.Time) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return !n.keyframeAt.Before(since)
}

func waitForKeyframeRequests(t *testing.T, recorder *sessionVideoNative, before time.Time) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		hardwareKeyframes.mu.Lock()
		pending, last := hardwareKeyframes.pending, hardwareKeyframes.last
		hardwareKeyframes.mu.Unlock()
		if !pending && (last.Equal(before) || recorder.sentKeyframeSince(last)) {
			return
		}
		if time.Now().After(deadline) {
			t.Error("a keyframe request did not finish")
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (n *sessionVideoNative) get() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Clone(n.calls)
}

func useSessionTestGlobals(t *testing.T) *sessionVideoNative {
	t.Helper()
	if active := getActiveSessions(); active != 0 {
		t.Fatalf("a previous test left %d sessions", active)
	}
	recorder := &sessionVideoNative{}
	hardwareKeyframes.mu.Lock()
	keyframeBefore := hardwareKeyframes.last
	hardwareKeyframes.mu.Unlock()
	originalNative, originalConfig := nativeInstance, config
	nativeInstance = recorder
	config = &Config{VideoSleepAfterSec: -1}
	hostDisplayAdvertiseLock.Lock()
	originalAdvertised := hostDisplayAdvertised
	hostDisplayAdvertised = true
	hostDisplayAdvertiseLock.Unlock()
	usbStateLock.Lock()
	originalUSBState := usbState
	usbState = usbgadget.USBStateNotAttached
	usbStateLock.Unlock()
	t.Cleanup(func() {
		waitForKeyframeRequests(t, recorder, keyframeBefore)
		videoPauseMu.Lock()
		if videoIdleTimer != nil {
			videoIdleTimer.Stop()
		}
		videoPauseMu.Unlock()
		usbStateLock.Lock()
		usbState = originalUSBState
		usbStateLock.Unlock()
		hostDisplayAdvertiseLock.Lock()
		hostDisplayAdvertised = originalAdvertised
		hostDisplayAdvertiseLock.Unlock()
		nativeInstance, config = originalNative, originalConfig
	})
	return recorder
}

var (
	offerVP8 = webrtc.RTPCodecParameters{
		RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeVP8, ClockRate: 90000},
		PayloadType:        120,
	}
	offerH264 = webrtc.RTPCodecParameters{
		RTPCodecCapability: webrtc.RTPCodecCapability{
			MimeType:    webrtc.MimeTypeH264,
			ClockRate:   90000,
			SDPFmtpLine: "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=42e01f",
		},
		PayloadType: 126,
	}
	offerPCMU = webrtc.RTPCodecParameters{
		RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypePCMU, ClockRate: 8000},
		PayloadType:        0,
	}
)

type browserPeer struct {
	pc      *webrtc.PeerConnection
	answer  webrtc.SessionDescription
	session *Session
	tracks  chan *webrtc.TrackRemote
}

func connectBrowser(t *testing.T, videoCodecs ...webrtc.RTPCodecParameters) *browserPeer {
	t.Helper()
	mediaEngine := &webrtc.MediaEngine{}
	for _, codec := range videoCodecs {
		if err := mediaEngine.RegisterCodec(codec, webrtc.RTPCodecTypeVideo); err != nil {
			t.Fatal(err)
		}
	}
	if err := mediaEngine.RegisterCodec(offerPCMU, webrtc.RTPCodecTypeAudio); err != nil {
		t.Fatal(err)
	}
	pc, err := webrtc.NewAPI(webrtc.WithMediaEngine(mediaEngine)).NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pc.GracefulClose() })

	peer := &browserPeer{pc: pc, tracks: make(chan *webrtc.TrackRemote, 1)}
	pc.OnTrack(func(track *webrtc.TrackRemote, _ *webrtc.RTPReceiver) { peer.tracks <- track })
	for _, kind := range []webrtc.RTPCodecType{webrtc.RTPCodecTypeVideo, webrtc.RTPCodecTypeAudio} {
		if _, err := pc.AddTransceiverFromKind(kind, webrtc.RTPTransceiverInit{
			Direction: webrtc.RTPTransceiverDirectionRecvonly,
		}); err != nil {
			t.Fatal(err)
		}
	}
	channel, err := pc.CreateDataChannel("probe", nil)
	if err != nil {
		t.Fatal(err)
	}
	opened := make(chan struct{})
	channel.OnOpen(func() { close(opened) })

	offer, err := pc.CreateOffer(nil)
	if err != nil {
		t.Fatal(err)
	}
	gathered := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(offer); err != nil {
		t.Fatal(err)
	}
	<-gathered
	offerJSON, err := json.Marshal(pc.LocalDescription())
	if err != nil {
		t.Fatal(err)
	}

	peer.session, err = newSession(SessionConfig{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = peer.session.peerConnection.GracefulClose() })
	encodedAnswer, err := peer.session.ExchangeOffer(base64.StdEncoding.EncodeToString(offerJSON))
	if err != nil {
		t.Fatalf("KVM sent no answer: %v", err)
	}
	answerJSON, err := base64.StdEncoding.DecodeString(encodedAnswer)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(answerJSON, &peer.answer); err != nil {
		t.Fatal(err)
	}
	if err := pc.SetRemoteDescription(peer.answer); err != nil {
		t.Fatalf("browser rejected the answer: %v", err)
	}

	select {
	case <-opened:
	case <-time.After(10 * time.Second):
		t.Fatalf("data channel did not open; peer connection is %s", pc.ConnectionState())
	}
	return peer
}

func waitForSessions(t *testing.T, active int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for getActiveSessions() != active {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for the KVM to count %d sessions", active)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (p *browserPeer) close(t *testing.T) {
	t.Helper()
	_ = p.pc.GracefulClose()
	_ = p.session.peerConnection.GracefulClose()
}

func answerVideoDirection(t *testing.T, answer webrtc.SessionDescription) string {
	t.Helper()
	parsed, err := answer.Unmarshal()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range parsed.MediaDescriptions {
		if m.MediaName.Media != "video" {
			continue
		}
		if m.MediaName.Port.Value == 0 {
			return "rejected"
		}
		for _, direction := range []string{"sendrecv", "sendonly", "recvonly", "inactive"} {
			if _, ok := m.Attribute(direction); ok {
				return direction
			}
		}
		return "sendrecv"
	}
	t.Fatal("answer has no video section")
	return ""
}

func TestOfferWithoutH264ConnectsWithoutVideo(t *testing.T) {
	useSessionTestGlobals(t)

	browser := connectBrowser(t, offerVP8)
	waitForSessions(t, 1)

	if direction := answerVideoDirection(t, browser.answer); direction != "inactive" {
		t.Errorf("answer video section is %s, want inactive", direction)
	}
	if browser.session.VideoTrack != nil {
		t.Errorf("session has a %s video track, want none", browser.session.codecMimeType)
	}
	browser.close(t)
	waitForSessions(t, 0)
}

func TestOfferWithH264GetsVideoAfterSessionWithoutVideo(t *testing.T) {
	recorder := useSessionTestGlobals(t)

	withoutVideo := connectBrowser(t, offerVP8)
	waitForSessions(t, 1)
	withVideo := connectBrowser(t, offerVP8, offerH264)
	waitForSessions(t, 2)

	if direction := answerVideoDirection(t, withVideo.answer); direction != "sendonly" {
		t.Errorf("answer video section is %s, want sendonly", direction)
	}
	encoderDeadline := time.Now().Add(5 * time.Second)
	for calls := recorder.get(); !slices.Equal(calls, []string{"set-codec:0", "start"}); calls = recorder.get() {
		if time.Now().After(encoderDeadline) {
			t.Fatalf("native calls = %v, want the encoder running with H.264", calls)
		}
		time.Sleep(10 * time.Millisecond)
	}

	frame := []byte{0x00, 0x00, 0x00, 0x01, 0x65, 0x88, 0x84, 0x00, 0x33, 0xff}
	var track *webrtc.TrackRemote
	var pts time.Duration
	deadline := time.After(10 * time.Second)
	for track == nil {
		pts += time.Second / 30
		if _, _, err := withVideo.session.writeVideoFrame(videoClockHardware, frame, pts); err != nil {
			t.Fatal(err)
		}
		select {
		case track = <-withVideo.tracks:
		case <-time.After(30 * time.Millisecond):
		case <-deadline:
			t.Fatal("browser received no video")
		}
	}
	if track.Kind() != webrtc.RTPCodecTypeVideo || track.Codec().MimeType != webrtc.MimeTypeH264 {
		t.Fatalf("browser received %s %s, want H.264 video", track.Kind(), track.Codec().MimeType)
	}

	withVideo.close(t)
	withoutVideo.close(t)
	waitForSessions(t, 0)
}

func TestOnlyVideoViewersKeepGuestCaptureRunning(t *testing.T) {
	useSessionTestGlobals(t)
	guest := &osServicesService{}

	data := connectBrowser(t, offerVP8)
	waitForSessions(t, 1)
	if guest.VideoWanted() {
		t.Error("a session without video started capture")
	}
	first := connectBrowser(t, offerH264)
	second := connectBrowser(t, offerH264)
	waitForSessions(t, 3)
	first.close(t)
	waitForSessions(t, 2)
	time.Sleep(captureHold)
	if !guest.VideoWanted() {
		t.Error("capture stopped while a viewer watched")
	}
	second.close(t)
	waitForSessions(t, 1)
	if !guest.VideoWanted() {
		t.Error("capture stopped without time for the next viewer")
	}
	time.Sleep(captureHold)
	if guest.VideoWanted() {
		t.Error("capture continued without a viewer")
	}
	data.close(t)
	waitForSessions(t, 0)
}

func TestBrowserGetsTheVideoFromBeforeTheConnection(t *testing.T) {
	useSessionTestGlobals(t)
	for name, source := range map[string]videoClockSource{"hardware": videoClockHardware, "service": videoClockService} {
		t.Run(name, func(t *testing.T) { testVideoFromBeforeTheConnection(t, source) })
	}
}

func testVideoFromBeforeTheConnection(t *testing.T, source videoClockSource) {
	unit := func(header, id byte) []byte { return []byte{0, 0, 0, 1, header, 0x88, 0x80 | id} }

	session := &Session{codecMimeType: webrtc.MimeTypeH264}
	session.videoSender, _ = videosend.New(playoutdelay.Factory{})
	for id, header := range []byte{0x41, 0x65, 0x41, 0x65, 0x41, 0x41} {
		if _, sent, err := session.writeVideoFrame(source, unit(header, byte(id)), time.Duration(id)*20*time.Millisecond); sent || err != nil {
			t.Fatalf("frame %d before the connection: sent %v, error %v", id, sent, err)
		}
	}
	var ids []byte
	for _, frame := range session.earlyVideo {
		ids = append(ids, frame.data[6]&0x7f)
	}
	if !slices.Equal(ids, []byte{3, 4, 5}) {
		t.Fatalf("kept frames %v, want the last keyframe and the frames after it", ids)
	}

	browser := connectBrowser(t, offerH264)
	waitForVideoStart(t, browser.session)
	browser.session.videoClockMu.Lock()
	browser.session.videoStarted, browser.session.videoReady = false, false
	browser.session.videoClockMu.Unlock()
	for id, header := range []byte{0x65, 0x41, 0x41} {
		if _, sent, err := browser.session.writeVideoFrame(source, unit(header, byte(id)), time.Duration(id)*20*time.Millisecond); sent || err != nil {
			t.Fatalf("frame %d: sent %v, error %v", id, sent, err)
		}
	}
	browser.session.startVideo()
	var track *webrtc.TrackRemote
	select {
	case track = <-browser.tracks:
	case <-time.After(10 * time.Second):
		t.Fatal("the browser received no video")
	}
	_ = track.SetReadDeadline(time.Now().Add(10 * time.Second))
	for id := range byte(3) {
		packet, _, err := track.ReadRTP()
		if err != nil {
			t.Fatal(err)
		}
		if payload := packet.Payload; payload[len(payload)-1] != 0x80|id {
			t.Fatalf("packet %d has the payload %x", id, payload)
		}
	}
	browser.close(t)
	waitForSessions(t, 0)
}

func TestAClosedSessionDoesNotStartVideo(t *testing.T) {
	recorder := useSessionTestGlobals(t)
	started := time.Now()
	session := &Session{done: make(chan struct{})}
	session.close()

	session.startVideo()
	time.Sleep(2 * hardwareKeyframeMinInterval)
	if recorder.sentKeyframeSince(started) {
		t.Error("a closed session requested a keyframe")
	}
}

func TestSessionWithoutVideoLeavesOSServicesCodec(t *testing.T) {
	useSessionTestGlobals(t)
	service := &osServicesService{start: time.Now(), stateSignal: make(chan struct{}, 1)}
	service.video.init(service)
	service.link = ffs.NewLink(osServicesLogger, "")
	service.session = osservices.New(service, service.config().sessionSettings(osservices.CodecH265))
	service.link.SetSession(service.session)
	t.Cleanup(func() {
		close(service.video.ops)
		close(service.video.frames)
	})
	codec := func() osservices.Codec {
		var c osservices.Codec
		service.do(func(session *osservices.Session) { c = session.Settings().Codec })
		return c
	}

	service.browserChanged(&Session{})
	if got := codec(); got != osservices.CodecH265 {
		t.Errorf("after a session without video, OS Services codec = %s, want H.265 as before", got)
	}

	track, err := webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeH264}, "video", "kvm")
	if err != nil {
		t.Fatal(err)
	}
	service.browserChanged(&Session{codecMimeType: webrtc.MimeTypeH264, VideoTrack: track})
	if got := codec(); got != osservices.CodecH264 {
		t.Errorf("after an H.264 session, OS Services codec = %s, want H.264", got)
	}
}

func waitForVideoStart(t *testing.T, session *Session) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		session.videoClockMu.Lock()
		ready := session.videoReady
		session.videoClockMu.Unlock()
		if ready {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the session did not start its video")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

type sleepRecordingNative struct {
	native.EmptyNativeInterface
	slept chan struct{}
}

func (n *sleepRecordingNative) VideoSleepModeSupported() bool { return true }

func (n *sleepRecordingNative) VideoSetSleepMode(enabled bool) error {
	if enabled {
		close(n.slept)
	}
	return nil
}

func TestCaptureDoesNotSleepWhileItWaitsForTheNextViewer(t *testing.T) {
	useSessionTestGlobals(t)
	recorder := nativeInstance
	sleeper := &sleepRecordingNative{slept: make(chan struct{})}
	nativeInstance = sleeper
	config.VideoSleepAfterSec = 1
	t.Cleanup(func() {
		stopVideoSleepModeTicker()
		nativeInstance = recorder
	})

	onLastSessionDisconnected()
	select {
	case <-sleeper.slept:
		t.Fatal("the capture went to sleep during the hold")
	case <-time.After(1500 * time.Millisecond):
	}

	videoPauseMu.Lock()
	videoIdleTimer.Reset(0)
	videoPauseMu.Unlock()
	select {
	case <-sleeper.slept:
	case <-time.After(5 * time.Second):
		t.Fatal("the capture did not sleep after the hold")
	}
}

func TestVideoUsesTheCodecOfTheBrowserThatTookOver(t *testing.T) {
	const h264, h265 = webrtc.MimeTypeH264, webrtc.MimeTypeH265
	newViewer := func(codec string) *Session {
		track, err := webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{MimeType: codec}, "video", "kvm")
		if err != nil {
			t.Fatal(err)
		}
		return &Session{codecMimeType: codec, VideoTrack: track}
	}
	for _, tc := range []struct {
		name        string
		before      string
		after       string
		lateConnect bool
		vnc         bool
		want        []string
	}{
		{name: "H.264 to H.265", before: h264, after: h265, want: []string{"stop", "set-codec:1", "start"}},
		{name: "H.265 to H.264", before: h265, after: h264, want: []string{"stop", "set-codec:0", "start"}},
		{name: "the same codec keeps the video running", before: h265, after: h265},
		{name: "a VNC viewer is connected", before: h264, after: h265, vnc: true, want: []string{"stop", "set-codec:1", "start"}},
		{name: "the old browser connects after the takeover", before: h264, after: h265, lateConnect: true, vnc: true,
			want: []string{"stop", "set-codec:1", "start"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := useSessionTestGlobals(t)
			replaced, current := newViewer(tc.before), newViewer(tc.after)
			previousSession := currentSession
			previousCodec := nativeVideoCodec.Swap(int32(sessionVideoCodecType(replaced)))
			currentSession = current
			vncVideoHeld.Store(tc.vnc)
			t.Cleanup(func() {
				currentSession = previousSession
				nativeVideoCodec.Store(previousCodec)
				vncVideoHeld.Store(false)
			})

			if tc.lateConnect {
				prepareVideo(current)
			}
			incrActiveSessions()
			t.Cleanup(func() { decrActiveSessions() })
			if tc.lateConnect {
				onFirstSessionConnected(replaced)
			} else {
				prepareVideo(current)
			}

			if calls := recorder.get(); !slices.Equal(calls, tc.want) {
				t.Errorf("native calls = %v, want %v", calls, tc.want)
			}
		})
	}
}
