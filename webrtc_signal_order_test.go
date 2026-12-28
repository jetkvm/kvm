package kvm

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/jetkvm/kvm/internal/network/types"
	"github.com/pion/webrtc/v4"
	"github.com/rs/zerolog"
)

type signalMessage struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
}

func signalingPair(t *testing.T) (*websocket.Conn, *websocket.Conn) {
	t.Helper()
	accepted := make(chan *websocket.Conn, 1)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		accepted <- conn
		<-release
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) })

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.CloseNow() })
	return <-accepted, client
}

func browserOffer(t *testing.T) string {
	t.Helper()
	pc, err := webrtc.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pc.Close() })
	if _, err := pc.CreateDataChannel("rpc", nil); err != nil {
		t.Fatal(err)
	}
	offer, err := pc.CreateOffer(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := pc.SetLocalDescription(offer); err != nil {
		t.Fatal(err)
	}
	offerJSON, err := json.Marshal(pc.LocalDescription())
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(offerJSON)
}

func readSignals(t *testing.T, conn *websocket.Conn, n int) []signalMessage {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	messages := make([]signalMessage, 0, n)
	for len(messages) < n {
		_, data, err := conn.Read(ctx)
		if err != nil {
			t.Fatalf("got %d of %d signaling messages: %v", len(messages), n, err)
		}
		var message signalMessage
		if err := json.Unmarshal(data, &message); err != nil {
			t.Fatal(err)
		}
		messages = append(messages, message)
	}
	return messages
}

func candidateAddress(candidate string) string {
	fields := strings.Fields(candidate)
	if len(fields) < 8 || fields[1] != "1" {
		return ""
	}
	return strings.Join(fields[:8], " ")
}

func gatheredCandidates(t *testing.T, s *Session) []string {
	t.Helper()
	var candidates []string
	for line := range strings.SplitSeq(s.peerConnection.LocalDescription().SDP, "\n") {
		if candidate, ok := strings.CutPrefix(strings.TrimSpace(line), "a="); ok && candidateAddress(candidate) != "" {
			candidates = append(candidates, candidateAddress(candidate))
		}
	}
	if len(candidates) == 0 {
		t.Fatal("the KVM gathered no candidates")
	}
	slices.Sort(candidates)
	return candidates
}

func startSlowTakeover(t *testing.T, during func(next *Session)) {
	t.Helper()
	oldCurrent, oldRelease, oldConfig := currentSession, releaseHeldInput, config
	t.Cleanup(func() {
		currentSession, releaseHeldInput, config = oldCurrent, oldRelease, oldConfig
	})
	config = &Config{NetworkConfig: &types.NetworkConfig{}}
	currentSession = newInputTestSession(t)
	releaseHeldInput = func() {
		next := currentSession
		<-webrtc.GatheringCompletePromise(next.peerConnection)
		during(next)
	}
}

func endSessionOnCleanup(t *testing.T, s *Session) {
	t.Helper()
	t.Cleanup(func() {
		_ = s.peerConnection.GracefulClose()
		select {
		case <-s.done:
		case <-time.After(5 * time.Second):
			t.Error("the KVM session did not end")
		}
	})
}

func TestAnswerGoesOutBeforeCandidatesGatheredDuringTakeover(t *testing.T) {
	server, client := signalingPair(t)
	var session *Session
	startSlowTakeover(t, func(next *Session) { session = next })

	logger := zerolog.Nop()
	if err := handleSessionRequest(context.Background(), server, WebRTCSessionRequest{Sd: browserOffer(t)}, false, "test", &logger); err != nil {
		t.Fatal(err)
	}
	endSessionOnCleanup(t, session)

	want := gatheredCandidates(t, session)
	messages := readSignals(t, client, 1+len(want))
	if messages[0].Type != "answer" {
		t.Fatalf("the first signaling message is %q, not the answer", messages[0].Type)
	}
	var got []string
	for _, message := range messages[1:] {
		if message.Type != "new-ice-candidate" {
			t.Fatalf("got %q after the answer, want only candidates", message.Type)
		}
		var candidate webrtc.ICECandidateInit
		if err := json.Unmarshal(message.Data, &candidate); err != nil {
			t.Fatal(err)
		}
		got = append(got, candidateAddress(candidate.Candidate))
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("candidates sent = %q, gathered = %q", got, want)
	}
}

func TestSessionThatEndsBeforeItsAnswerSendsNothing(t *testing.T) {
	server, client := signalingPair(t)
	var session *Session
	startSlowTakeover(t, func(next *Session) {
		session = next
		next.close()
	})

	logger := zerolog.Nop()
	if err := handleSessionRequest(context.Background(), server, WebRTCSessionRequest{Sd: browserOffer(t)}, false, "test", &logger); err != nil {
		t.Fatal(err)
	}
	endSessionOnCleanup(t, session)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	read := make(chan error, 1)
	go func() {
		_, data, err := client.Read(ctx)
		if err == nil {
			err = fmt.Errorf("an ended session sent %s", data)
		}
		read <- err
	}()
	_ = server.Close(websocket.StatusNormalClosure, "")
	if err := <-read; websocket.CloseStatus(err) != websocket.StatusNormalClosure {
		t.Fatal(err)
	}
}

func TestSignalingPeerFollowsSocketOwnership(t *testing.T) {
	st := setupSessionTimeoutTest(t, "noPassword", 0)
	first, _ := signalingPair(t)
	second, _ := signalingPair(t)
	local := st.openLocalSession()
	local.signaling = first
	if signalingPeer(first) != local.peerConnection || signalingPeer(second) != nil {
		t.Fatal("only the socket with the accepted offer should have a peer")
	}
	cloud := st.openLocalSession()
	cloud.local = false
	cloud.signaling = second
	if signalingPeer(first) != nil || signalingPeer(second) != cloud.peerConnection {
		t.Fatal("only the new socket should have a peer after takeover")
	}
}
