package kvm

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jetkvm/kvm/internal/native"
)

var tailnetPeer = netip.MustParseAddr("127.0.0.2")

func withTailscaleOnlyGate(t *testing.T) string {
	t.Helper()
	withScriptInstalledTailscale(t, false, "")
	previousThroughTunnel, previousNative := webGate.throughTunnel, nativeInstance
	t.Cleanup(func() {
		webGate.throughTunnel, nativeInstance = previousThroughTunnel, previousNative
	})
	webGate.throughTunnel = func(local, remote netip.Addr) bool {
		return local.IsValid() && remote == tailnetPeer
	}
	nativeInstance = &native.EmptyNativeInterface{}

	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ws" {
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			_, _, _ = conn.Read(context.Background())
			return
		}
		_, _ = io.WriteString(w, "ok")
	}))
	srv.Listener = &gatedListener{Listener: srv.Listener, gate: webGate}
	srv.Start()
	t.Cleanup(srv.Close)
	return srv.Listener.Addr().String()
}

func dialFrom(t *testing.T, from netip.Addr, address string) net.Conn {
	t.Helper()
	dialer := net.Dialer{LocalAddr: &net.TCPAddr{IP: from.AsSlice()}, Timeout: 5 * time.Second}
	conn, err := dialer.Dial("tcp", address)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func answer(t *testing.T, conn net.Conn) (string, error) {
	t.Helper()
	require.NoError(t, conn.SetDeadline(time.Now().Add(5*time.Second)))
	if _, err := io.WriteString(conn, "GET / HTTP/1.1\r\nHost: kvm\r\n\r\n"); err != nil {
		return "", err
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	return string(body), err
}

func assertClosedWithoutAnswer(t *testing.T, conn net.Conn, message string) {
	t.Helper()
	_, err := answer(t, conn)
	var netErr net.Error
	if assert.Error(t, err, message) && errors.As(err, &netErr) {
		assert.False(t, netErr.Timeout(), message)
	}
}

func storedTailscaleOnlyAccess(t *testing.T) bool {
	t.Helper()
	data, err := os.ReadFile(configPath)
	require.NoError(t, err)
	var stored Config
	require.NoError(t, json.Unmarshal(data, &stored))
	return stored.TailscaleOnlyAccess
}

func TestTailscaleOnlyAccessAnswersOnlyConnectionsThroughTailscale(t *testing.T) {
	address := withTailscaleOnlyGate(t)
	lan := netip.MustParseAddr("127.0.0.1")

	body, err := answer(t, dialFrom(t, lan, address))
	require.NoError(t, err)
	assert.Equal(t, "ok", body)

	require.NoError(t, webGate.setTailscaleOnly(true))
	assert.True(t, storedTailscaleOnlyAccess(t))

	for range 3 {
		assertClosedWithoutAnswer(t, dialFrom(t, lan, address), "a connection from the local network")
	}
	body, err = answer(t, dialFrom(t, tailnetPeer, address))
	require.NoError(t, err)
	assert.Equal(t, "ok", body)

	require.NoError(t, webGate.setTailscaleOnly(false))
	body, err = answer(t, dialFrom(t, lan, address))
	require.NoError(t, err)
	assert.Equal(t, "ok", body)
}

func TestTurningOnTailscaleOnlyAccessClosesOpenLocalNetworkConnections(t *testing.T) {
	address := withTailscaleOnlyGate(t)
	lanConn := dialFrom(t, netip.MustParseAddr("127.0.0.1"), address)
	tailnetConn := dialFrom(t, tailnetPeer, address)
	for _, conn := range []net.Conn{lanConn, tailnetConn} {
		body, err := answer(t, conn)
		require.NoError(t, err)
		require.Equal(t, "ok", body)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	socket, _, err := websocket.Dial(ctx, "ws://"+address+"/ws", &websocket.DialOptions{
		HTTPClient: &http.Client{Transport: &http.Transport{DialContext: (&net.Dialer{
			LocalAddr: &net.TCPAddr{IP: net.ParseIP("127.0.0.1")},
		}).DialContext}},
	})
	require.NoError(t, err)
	defer socket.CloseNow()

	require.NoError(t, webGate.setTailscaleOnly(true))

	assertClosedWithoutAnswer(t, lanConn, "the keep-alive connection from the local network")
	_, _, err = socket.Read(ctx)
	assert.Error(t, err, "the WebSocket from the local network is closed")
	assert.NotErrorIs(t, ctx.Err(), context.DeadlineExceeded)

	body, err := answer(t, tailnetConn)
	require.NoError(t, err)
	assert.Equal(t, "ok", body, "the connection through Tailscale stays open")
}

func TestTailscaleOnlyAccessTurnsOnOnlyInASessionThroughTailscale(t *testing.T) {
	withTailscaleOnlyGate(t)

	for name, session := range map[string]*Session{
		"no session":                            nil,
		"local network":                         {local: true},
		"through Tailscale that is not running": {local: true, throughTailscale: true},
	} {
		t.Run(name, func(t *testing.T) {
			state, err := rpcSetTailscaleOnlyAccess(session, true)
			require.Error(t, err)
			assert.False(t, state.Enabled)
			assert.False(t, config.TailscaleOnlyAccess)
		})
	}

	state, err := rpcGetTailscaleOnlyAccess(&Session{local: true, throughTailscale: true})
	require.NoError(t, err)
	assert.Equal(t, TailscaleOnlyAccess{Enabled: false, ThroughTailscale: true}, state)
}

func TestTailscaleOnlyAccessTurnsOffInAnySession(t *testing.T) {
	address := withTailscaleOnlyGate(t)
	require.NoError(t, webGate.setTailscaleOnly(true))

	state, err := rpcSetTailscaleOnlyAccess(&Session{local: true}, false)
	require.NoError(t, err)
	assert.Equal(t, TailscaleOnlyAccess{}, state)
	assert.False(t, storedTailscaleOnlyAccess(t))

	body, err := answer(t, dialFrom(t, netip.MustParseAddr("127.0.0.1"), address))
	require.NoError(t, err)
	assert.Equal(t, "ok", body)
}

func TestTurningOffTailscaleOnlyAccessRewritesAStaleConfigFile(t *testing.T) {
	withTailscaleOnlyGate(t)
	config.TailscaleOnlyAccess = true
	require.NoError(t, SaveConfig())
	config.TailscaleOnlyAccess = false

	require.NoError(t, setTailscaleOnlyAccess(nil, false))

	assert.False(t, storedTailscaleOnlyAccess(t))
}

func TestDisplayTurnsOffTailscaleOnlyAccess(t *testing.T) {
	address := withTailscaleOnlyGate(t)
	require.NoError(t, webGate.setTailscaleOnly(true))

	turnOffTailscaleOnlyAccessOnDisplay()

	assert.False(t, config.TailscaleOnlyAccess)
	assert.False(t, storedTailscaleOnlyAccess(t))
	body, err := answer(t, dialFrom(t, netip.MustParseAddr("127.0.0.1"), address))
	require.NoError(t, err)
	assert.Equal(t, "ok", body)
}

func TestTailscaleCallsThatLeaveTheTailnetAreRefusedWhileTailscaleOnlyAccessIsOn(t *testing.T) {
	withTailscaleOnlyGate(t)
	config.TailscaleEnabled = true
	config.TailscaleControlURL = "https://headscale.example.com"
	require.NoError(t, webGate.setTailscaleOnly(true))

	for name, call := range map[string]func() error{
		"disable":               func() error { return rpcSetTailscaleEnabled(false) },
		"log in with a new key": func() error { return rpcLoginTailscale("tskey-auth-other") },
		"log out":               rpcLogoutTailscale,
		"change control server": func() error { return rpcSetTailscaleControlURL("") },
		"turn on loopback-only": func() error { return rpcSetLocalLoopbackOnly(true) },
	} {
		t.Run(name, func(t *testing.T) {
			assert.ErrorIs(t, call(), errTailscaleOnlyAccessOn)
		})
	}

	assert.True(t, config.TailscaleEnabled)
	assert.Equal(t, "https://headscale.example.com", config.TailscaleControlURL)
	assert.False(t, config.LocalLoopbackOnly)
	assert.True(t, config.TailscaleOnlyAccess)
}
