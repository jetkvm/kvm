package videosend

import (
	"bytes"
	"math/rand/v2"
	"net"
	"runtime"
	"testing"
	"time"

	"github.com/jetkvm/kvm/internal/playoutdelay"
	"github.com/pion/interceptor"
	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/pion/rtp/codecs"
	"github.com/pion/turn/v4"
	"github.com/pion/webrtc/v4"
)

var hasEngine = runtime.GOOS == "linux" && runtime.GOARCH == "arm"

var testPlayout = playoutdelay.New(1)

type connection struct {
	sender *Sender
	local  *webrtc.TrackLocalStaticSample
	pc     *webrtc.PeerConnection
	remote *webrtc.PeerConnection
	tracks chan *webrtc.TrackRemote
}

func connect(t *testing.T, mimeType string, configuration webrtc.Configuration) *connection {
	t.Helper()
	newAPI := func(sender *Sender) *webrtc.API {
		media := &webrtc.MediaEngine{}
		if err := media.RegisterCodec(webrtc.RTPCodecParameters{
			RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: mimeType, ClockRate: 90000},
			PayloadType:        102,
		}, webrtc.RTPCodecTypeVideo); err != nil {
			t.Fatal(err)
		}
		for _, uri := range []string{playoutdelay.URI, AbsSendTimeURI} {
			if err := media.RegisterHeaderExtension(webrtc.RTPHeaderExtensionCapability{URI: uri}, webrtc.RTPCodecTypeVideo); err != nil {
				t.Fatal(err)
			}
		}
		settings, registry := webrtc.SettingEngine{}, &interceptor.Registry{}
		settings.SetIncludeLoopbackCandidate(true)
		if sender != nil {
			registry.Add(testPlayout)
			if err := sender.Configure(&settings, registry); err != nil {
				t.Fatal(err)
			}
		} else {
			settings.DisableSRTPReplayProtection(true)
		}
		return webrtc.NewAPI(webrtc.WithMediaEngine(media), webrtc.WithSettingEngine(settings), webrtc.WithInterceptorRegistry(registry))
	}

	sender, err := New(testPlayout)
	if err != nil {
		t.Fatal(err)
	}
	c := &connection{sender: sender, tracks: make(chan *webrtc.TrackRemote, 1)}
	if c.pc, err = newAPI(sender).NewPeerConnection(configuration); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.pc.GracefulClose() })
	sender.Watch(c.pc)
	if c.remote, err = newAPI(nil).NewPeerConnection(webrtc.Configuration{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.remote.GracefulClose() })
	c.remote.OnTrack(func(track *webrtc.TrackRemote, _ *webrtc.RTPReceiver) { c.tracks <- track })
	connected := make(chan struct{})
	c.remote.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		if state == webrtc.PeerConnectionStateConnected {
			close(connected)
		}
	})

	c.local, err = webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{MimeType: mimeType}, "video", "kvm")
	if err != nil {
		t.Fatal(err)
	}
	rtpSender, err := c.pc.AddTrack(c.local)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			if _, _, err := rtpSender.ReadRTCP(); err != nil {
				return
			}
		}
	}()
	if _, err := c.remote.AddTransceiverFromKind(webrtc.RTPCodecTypeVideo, webrtc.RTPTransceiverInit{
		Direction: webrtc.RTPTransceiverDirectionRecvonly,
	}); err != nil {
		t.Fatal(err)
	}
	exchange := func(from, to *webrtc.PeerConnection, create func() (webrtc.SessionDescription, error)) {
		description, err := create()
		if err != nil {
			t.Fatal(err)
		}
		gathered := webrtc.GatheringCompletePromise(from)
		if err := from.SetLocalDescription(description); err != nil {
			t.Fatal(err)
		}
		<-gathered
		if err := to.SetRemoteDescription(*from.LocalDescription()); err != nil {
			t.Fatal(err)
		}
	}
	exchange(c.remote, c.pc, func() (webrtc.SessionDescription, error) { return c.remote.CreateOffer(nil) })
	exchange(c.pc, c.remote, func() (webrtc.SessionDescription, error) { return c.pc.CreateAnswer(nil) })
	select {
	case <-connected:
	case <-time.After(20 * time.Second):
		t.Fatal("the peers did not connect")
	}
	for deadline := time.Now().Add(5 * time.Second); !sender.Connected(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the sender got no stream")
		}
	}
	return c
}

func nalUnit(header []byte, size int) []byte {
	unit := append([]byte{0, 0, 0, 1}, header...)
	for len(unit) < size+4 {
		unit = append(unit, byte(1+rand.N(255)))
	}
	return unit
}

func (c *connection) write(t *testing.T, frame []byte, elapsed time.Duration) uint32 {
	t.Helper()
	timestamp, sent, err := c.sender.WriteFrame(c.local, frame, elapsed)
	if err != nil || !sent {
		t.Fatalf("WriteFrame: sent %v, error %v", sent, err)
	}
	return timestamp
}

func (c *connection) track(t *testing.T) *webrtc.TrackRemote {
	t.Helper()
	var track *webrtc.TrackRemote
	for deadline := time.Now().Add(10 * time.Second); track == nil; {
		if time.Now().After(deadline) {
			t.Fatal("the peer received no video")
		}
		c.write(t, nalUnit([]byte{0x02, 0x01}, 20), 0)
		select {
		case track = <-c.tracks:
		case <-time.After(20 * time.Millisecond):
		}
	}
	c.sender.mu.Lock()
	last := uint16(c.sender.nextIndex - 1)
	c.sender.mu.Unlock()
	_ = track.SetReadDeadline(time.Now().Add(10 * time.Second))
	for {
		packet, _, err := track.ReadRTP()
		if err != nil {
			t.Fatal(err)
		}
		if packet.SequenceNumber == last {
			return track
		}
	}
}

func (c *connection) setNextIndex(index uint64) {
	c.sender.mu.Lock()
	defer c.sender.mu.Unlock()
	c.sender.nextIndex = index
}

func readFrame(t *testing.T, track *webrtc.TrackRemote, depacketizer rtp.Depacketizer, last *uint16) ([]byte, uint32) {
	t.Helper()
	var frame []byte
	for {
		packet, _, err := track.ReadRTP()
		if err != nil {
			t.Fatal(err)
		}
		if last != nil {
			if packet.SequenceNumber != *last+1 {
				t.Fatalf("sequence number %d follows %d", packet.SequenceNumber, *last)
			}
			*last = packet.SequenceNumber
		}
		data, err := depacketizer.Unmarshal(packet.Payload)
		if err != nil {
			t.Fatal(err)
		}
		frame = append(frame, data...)
		if packet.Marker {
			return frame, packet.Timestamp
		}
	}
}

func TestPeerReceivesTheFramesAcrossASequenceRollover(t *testing.T) {
	for _, test := range []struct {
		mimeType     string
		parameters   [][]byte
		slice        []byte
		depacketizer rtp.Depacketizer
	}{
		{webrtc.MimeTypeH264, [][]byte{{0x67}, {0x68}}, []byte{0x65}, &codecs.H264Packet{}},
		{webrtc.MimeTypeH265, [][]byte{{0x40, 0x01}, {0x42, 0x01}, {0x44, 0x01}}, []byte{0x26, 0x01}, &codecs.H265Packet{}},
	} {
		t.Run(test.mimeType, func(t *testing.T) {
			c := connect(t, test.mimeType, webrtc.Configuration{})
			c.setNextIndex(1<<16 - 1000)
			track := c.track(t)
			c.setNextIndex(1<<16 - 20)

			sizes := []int{3, 40, 1100, 1160, 1161, 1200, 1201, 2400, 30000, 60000}
			var frames [][]byte
			var timestamps []uint32
			last := uint16(1<<16 - 21)
			for i, size := range sizes {
				var frame []byte
				for _, header := range test.parameters {
					frame = append(frame, nalUnit(header, 20)...)
				}
				frame = append(frame, nalUnit(test.slice, size)...)
				frames = append(frames, frame)
				timestamps = append(timestamps, c.write(t, frame, time.Duration(i)*20*time.Millisecond))
				got, timestamp := readFrame(t, track, test.depacketizer, &last)
				if !bytes.Equal(got, frames[i]) {
					t.Fatalf("frame of %d bytes: the peer decoded %d different bytes", len(frames[i]), len(got))
				}
				if timestamp != timestamps[i] {
					t.Fatalf("timestamp %d, want %d", timestamp, timestamps[i])
				}
			}
			if last > 1<<15 {
				t.Fatal("the sequence numbers did not roll over")
			}
			if step := timestamps[1] - timestamps[0]; step != 1800 {
				t.Errorf("20 ms moved the clock by %d, want 1800", step)
			}
			c.sender.mu.Lock()
			direct := c.sender.engine != nil
			c.sender.mu.Unlock()
			if direct != hasEngine {
				t.Errorf("direct send = %v, want %v", direct, hasEngine)
			}
		})
	}
}

func TestEveryPacketCarriesThePlayoutDelayAndItsSendTime(t *testing.T) {
	c := connect(t, webrtc.MimeTypeH264, webrtc.Configuration{})
	track := c.track(t)
	ids := map[string]uint8{}
	for _, extension := range c.remote.GetReceivers()[0].GetParameters().HeaderExtensions {
		ids[extension.URI] = uint8(extension.ID)
	}
	before := time.Now()
	c.write(t, nalUnit([]byte{0x41}, 50000), 16*time.Millisecond)
	for marker := false; !marker; {
		packet, _, err := track.ReadRTP()
		if err != nil {
			t.Fatal(err)
		}
		marker = packet.Marker
		if got := packet.GetExtension(ids[playoutdelay.URI]); !bytes.Equal(got, []byte{0, 0, 1}) {
			t.Fatalf("playout delay % x, want 00 00 01", got)
		}
		var sendTime rtp.AbsSendTimeExtension
		if err := sendTime.Unmarshal(packet.GetExtension(ids[AbsSendTimeURI])); err != nil {
			t.Fatal(err)
		}
		if sent := sendTime.Estimate(time.Now()); sent.Before(before.Add(-time.Millisecond)) || sent.After(time.Now()) {
			t.Fatalf("send time %v, want one after %v", sent, before)
		}
	}
}

func TestLostPacketIsSentAgain(t *testing.T) {
	if !hasEngine {
		t.Skip("only the device sends directly")
	}
	c := connect(t, webrtc.MimeTypeH264, webrtc.Configuration{})
	track := c.track(t)
	c.write(t, nalUnit([]byte{0x41}, 5000), 16*time.Millisecond)
	var packets []*rtp.Packet
	for len(packets) == 0 || !packets[len(packets)-1].Marker {
		packet, _, err := track.ReadRTP()
		if err != nil {
			t.Fatal(err)
		}
		packets = append(packets, packet)
	}
	want := packets[1]
	if err := c.remote.WriteRTCP([]rtcp.Packet{&rtcp.TransportLayerNack{
		MediaSSRC: uint32(track.SSRC()),
		Nacks:     rtcp.NackPairsFromSequenceNumbers([]uint16{want.SequenceNumber}),
	}}); err != nil {
		t.Fatal(err)
	}
	got, _, err := track.ReadRTP()
	if err != nil {
		t.Fatal(err)
	}
	if got.SequenceNumber != want.SequenceNumber || got.Timestamp != want.Timestamp || !bytes.Equal(got.Payload, want.Payload) {
		t.Fatalf("got packet %d after the request for %d", got.SequenceNumber, want.SequenceNumber)
	}
}

// A browser asks again and again for packets that a full route loses. The
// answers stop after the burst, and video earns new ones for later packets.
func TestLostPacketsAreSentAgainWithinTheBudget(t *testing.T) {
	if !hasEngine {
		t.Skip("only the device sends directly")
	}
	c := connect(t, webrtc.MimeTypeH264, webrtc.Configuration{})
	c.sender.LimitResends(true)
	track := c.track(t)
	c.write(t, nalUnit([]byte{0x41}, 5000), 16*time.Millisecond)
	packet, _, err := track.ReadRTP()
	if err != nil {
		t.Fatal(err)
	}
	credit := func() int {
		c.sender.mu.Lock()
		defer c.sender.mu.Unlock()
		return c.sender.resendCredit
	}
	request := func(sequence uint16) *rtcp.TransportLayerNack {
		return &rtcp.TransportLayerNack{
			MediaSSRC: uint32(track.SSRC()),
			Nacks:     rtcp.NackPairsFromSequenceNumbers([]uint16{sequence}),
		}
	}
	before := credit()
	for range 2 * resendBurst {
		c.sender.resend(request(packet.SequenceNumber + 1000))
	}
	if credit() != before || c.sender.Overrun() {
		t.Fatalf("credit went from %d to %d for a packet that the sender does not have", before, credit())
	}
	nack := request(packet.SequenceNumber)
	for range 2 * resendBurst {
		c.sender.resend(nack)
	}
	after := credit()
	if before < resendBurst || after != 0 {
		t.Fatalf("credit went from %d to %d, want it used up", before, after)
	}
	if !c.sender.Overrun() || c.sender.Overrun() {
		t.Fatal("want the overrun reported one time")
	}
	c.write(t, nalUnit([]byte{0x41}, 1100*resendShare), 32*time.Millisecond)
	c.sender.resend(nack)
	if credit() < resendShare {
		t.Fatalf("credit %d after %d packets of video and a request from before the overrun", credit(), resendShare)
	}
}

// A bad radio link loses packets at random, also those that are sent again.
// The answers do not stop while it loses every fourth packet.
func TestRandomLossStaysWithinTheBudget(t *testing.T) {
	if !hasEngine {
		t.Skip("only the device sends directly")
	}
	c := connect(t, webrtc.MimeTypeH264, webrtc.Configuration{})
	c.sender.LimitResends(true)
	track := c.track(t)
	sends := 0
	for frame := range 200 {
		c.sender.mu.Lock()
		first := c.sender.nextIndex
		c.sender.mu.Unlock()
		c.write(t, nalUnit([]byte{0x41}, 20_000), time.Duration(frame)*16*time.Millisecond)
		c.sender.mu.Lock()
		next := c.sender.nextIndex
		c.sender.mu.Unlock()
		for index := first; index < next; index++ {
			for sends++; sends%4 == 0; sends++ {
				c.sender.resend(&rtcp.TransportLayerNack{
					MediaSSRC: uint32(track.SSRC()),
					Nacks:     rtcp.NackPairsFromSequenceNumbers([]uint16{uint16(index)}),
				})
			}
		}
		if c.sender.Overrun() {
			t.Fatalf("the answers stopped at frame %d", frame)
		}
	}
}

func TestVideoThroughARelayUsesPion(t *testing.T) {
	socket, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server, err := turn.NewServer(turn.ServerConfig{
		Realm: "test",
		AuthHandler: func(username, realm string, _ net.Addr) ([]byte, bool) {
			return turn.GenerateAuthKey(username, realm, "password"), true
		},
		PacketConnConfigs: []turn.PacketConnConfig{{
			PacketConn: socket,
			RelayAddressGenerator: &turn.RelayAddressGeneratorStatic{
				RelayAddress: net.IPv4(127, 0, 0, 1), Address: "127.0.0.1",
			},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	c := connect(t, webrtc.MimeTypeH264, webrtc.Configuration{
		ICETransportPolicy: webrtc.ICETransportPolicyRelay,
		ICEServers: []webrtc.ICEServer{{
			URLs: []string{"turn:" + socket.LocalAddr().String()}, Username: "user", Credential: "password",
		}},
	})
	frame := nalUnit([]byte{0x65}, 20000)
	track := c.track(t)
	for i := range 5 {
		c.write(t, frame, time.Duration(i)*time.Second/60)
		if got, _ := readFrame(t, track, &codecs.H264Packet{}, nil); !bytes.Equal(got, frame) {
			t.Fatalf("frame %d is different", i)
		}
	}
	if c.sender.net.current.Load() != nil {
		t.Error("the sender has a direct route around the relay")
	}
}
