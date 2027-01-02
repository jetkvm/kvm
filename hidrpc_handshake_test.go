package kvm

import (
	"testing"

	"github.com/jetkvm/kvm/internal/hidrpc"
	"github.com/pion/webrtc/v4"
	"github.com/rs/zerolog"
)

func TestHandshakeWithoutHidChannelIsDropped(t *testing.T) {
	session := &Session{done: make(chan struct{})}
	session.initQueues()
	log := zerolog.Nop()
	handle := getOnHidMessageHandler(session, &log, "hidrpc-unreliable-ordered")
	handle(webrtc.DataChannelMessage{Data: []byte{byte(hidrpc.TypeHandshake), hidrpc.Version}})

	onHidMessage(<-session.hidQueue[0], session)

	if session.hidRPCAvailable {
		t.Error("HID RPC is available without a channel to answer on")
	}
}
