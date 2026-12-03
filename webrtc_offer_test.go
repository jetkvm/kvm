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
	"github.com/jetkvm/kvm/internal/usbgadget"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
)

type sessionVideoNative struct {
	native.EmptyNativeInterface
	mu    sync.Mutex
	calls []string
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

func (n *sessionVideoNative) get() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Clone(n.calls)
}

func useSessionTestGlobals(t *testing.T) *sessionVideoNative {
	t.Helper()
	recorder := &sessionVideoNative{}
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
	waitFor(t, "KVM to count the session", func() bool {
		return peer.session.peerConnection.ICEConnectionState() == webrtc.ICEConnectionStateConnected
	})
	return peer
}

func waitFor(t *testing.T, what string, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !done() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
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
	recorder := useSessionTestGlobals(t)

	browser := connectBrowser(t, offerVP8)

	if direction := answerVideoDirection(t, browser.answer); direction != "inactive" && direction != "rejected" {
		t.Errorf("answer video section is %s, want inactive or rejected", direction)
	}
	if calls := recorder.get(); slices.Contains(calls, "start") {
		t.Errorf("a session without video started the encoder: %v", calls)
	}
	browser.close(t)
}

func TestOfferWithH264GetsVideoAfterSessionWithoutVideo(t *testing.T) {
	recorder := useSessionTestGlobals(t)

	withoutVideo := connectBrowser(t, offerVP8)
	withVideo := connectBrowser(t, offerVP8, offerH264)

	if direction := answerVideoDirection(t, withVideo.answer); direction != "sendonly" {
		t.Errorf("answer video section is %s, want sendonly", direction)
	}
	if calls := recorder.get(); !slices.Equal(calls, []string{"set-codec:0", "start"}) {
		t.Fatalf("native calls = %v, want the H.264 session to start the encoder", calls)
	}

	frame := []byte{0x00, 0x00, 0x00, 0x01, 0x65, 0x88, 0x84, 0x00, 0x33, 0xff}
	var track *webrtc.TrackRemote
	deadline := time.After(10 * time.Second)
	for track == nil {
		if err := withVideo.session.VideoTrack.WriteSample(media.Sample{Data: frame, Duration: time.Second / 30}); err != nil {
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
	waitFor(t, "the encoder to stop", func() bool {
		return slices.Equal(recorder.get(), []string{"set-codec:0", "start", "stop"})
	})
	withoutVideo.close(t)
}
