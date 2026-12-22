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
	"github.com/jetkvm/kvm/internal/wireguard"
)

var tunnelPeer = netip.MustParseAddr("127.0.0.2")

func withLocalAccessGate(t *testing.T) string {
	t.Helper()
	withScriptInstalledTailscale(t, false, "")
	previousThroughTunnel, previousNative := webGate.throughTunnel, nativeInstance
	previousLoggedIn, previousNetbirdConnected, previousWireguardUp := tailscaleLoggedIn, netbirdConnected, wireguardUp
	cloudConnectionStateLock.Lock()
	previousCloudState := cloudConnectionState
	cloudConnectionStateLock.Unlock()
	t.Cleanup(func() {
		webGate.throughTunnel, nativeInstance = previousThroughTunnel, previousNative
		tailscaleLoggedIn, netbirdConnected, wireguardUp = previousLoggedIn, previousNetbirdConnected, previousWireguardUp
		cloudConnectionStateLock.Lock()
		cloudConnectionState = previousCloudState
		cloudConnectionStateLock.Unlock()
	})
	webGate.throughTunnel = func(local, remote netip.Addr) bool {
		return local.IsValid() && remote == tunnelPeer
	}
	nativeInstance = &native.EmptyNativeInterface{}
	tailscaleLoggedIn = func() bool { return false }
	netbirdConnected = func() bool { return false }
	wireguardUp = func() bool { return storedWireguardConfig().Enabled }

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

func withTailscaleLoggedIn() {
	config.TailscaleEnabled = true
	config.TailscaleControlURL = "https://headscale.example.com"
	tailscaleLoggedIn = func() bool { return true }
}

func withNetbirdConnected() {
	config.NetbirdEnabled = true
	config.NetbirdManagementURL = "https://netbird.example.com"
	netbirdConnected = func() bool { return true }
}

func withWireguardOn() {
	config.WireguardConfig = &wireguard.Config{Enabled: true, Addresses: []string{"10.8.0.5/32"}, Peers: []wireguard.Peer{}}
}

func withCloudAdopted(t *testing.T) chan string {
	t.Helper()
	requests := make(chan string, 1)
	cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- r.Method + " " + r.URL.Path
	}))
	t.Cleanup(cloud.Close)
	config.CloudURL = cloud.URL
	config.CloudToken = "cloud-token"
	cloudConnectionStateLock.Lock()
	cloudConnectionState = CloudConnectionStateConnected
	cloudConnectionStateLock.Unlock()
	return requests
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

func storedConfig(t *testing.T) Config {
	t.Helper()
	data, err := os.ReadFile(configPath)
	require.NoError(t, err)
	var stored Config
	require.NoError(t, json.Unmarshal(data, &stored))
	return stored
}

func TestLocalAccessOffAnswersOnlyConnectionsThroughATunnel(t *testing.T) {
	address := withLocalAccessGate(t)
	lan := netip.MustParseAddr("127.0.0.1")

	body, err := answer(t, dialFrom(t, lan, address))
	require.NoError(t, err)
	assert.Equal(t, "ok", body)

	require.NoError(t, webGate.setLocalAccess(false))
	assert.True(t, storedConfig(t).LocalAccessDisabled)

	for range 3 {
		assertClosedWithoutAnswer(t, dialFrom(t, lan, address), "a connection from the local network")
	}
	body, err = answer(t, dialFrom(t, tunnelPeer, address))
	require.NoError(t, err)
	assert.Equal(t, "ok", body)

	require.NoError(t, webGate.setLocalAccess(true))
	body, err = answer(t, dialFrom(t, lan, address))
	require.NoError(t, err)
	assert.Equal(t, "ok", body)
}

func TestTurningOffLocalAccessClosesOpenLocalNetworkConnections(t *testing.T) {
	address := withLocalAccessGate(t)
	lanConn := dialFrom(t, netip.MustParseAddr("127.0.0.1"), address)
	tunnelConn := dialFrom(t, tunnelPeer, address)
	for _, conn := range []net.Conn{lanConn, tunnelConn} {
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

	require.NoError(t, webGate.setLocalAccess(false))

	assertClosedWithoutAnswer(t, lanConn, "the keep-alive connection from the local network")
	_, _, err = socket.Read(ctx)
	assert.Error(t, err, "the WebSocket from the local network is closed")
	assert.NotErrorIs(t, ctx.Err(), context.DeadlineExceeded)

	body, err := answer(t, tunnelConn)
	require.NoError(t, err)
	assert.Equal(t, "ok", body, "the connection through the tunnel stays open")
}

func TestLocalAccessTurnsOffOnlyFromARemoteSessionWithARemoteWayIn(t *testing.T) {
	for name, c := range map[string]struct {
		session *Session
		setUp   func(t *testing.T)
		refused error
	}{
		"no session":                      {session: nil, setUp: func(*testing.T) { withWireguardOn() }, refused: errNotRemote},
		"local network":                   {session: &Session{local: true}, setUp: func(*testing.T) { withWireguardOn() }, refused: errNotRemote},
		"through a tunnel with no way on": {session: &Session{local: true, throughTunnel: true}, setUp: func(*testing.T) {}, refused: errNoRemoteWayIn},
		"cloud with no way on":            {session: &Session{}, setUp: func(*testing.T) {}, refused: errNoRemoteWayIn},
		"through a tunnel with loopback-only": {session: &Session{local: true, throughTunnel: true}, setUp: func(*testing.T) {
			withWireguardOn()
			config.LocalLoopbackOnly = true
		}, refused: errLoopbackOnlyOn},
		"through WireGuard": {session: &Session{local: true, throughTunnel: true}, setUp: func(*testing.T) { withWireguardOn() }},
		"through Tailscale": {session: &Session{local: true, throughTunnel: true}, setUp: func(*testing.T) { withTailscaleLoggedIn() }},
		"through NetBird":   {session: &Session{local: true, throughTunnel: true}, setUp: func(*testing.T) { withNetbirdConnected() }},
		"through the cloud": {session: &Session{}, setUp: func(t *testing.T) { withCloudAdopted(t) }},
	} {
		t.Run(name, func(t *testing.T) {
			withLocalAccessGate(t)
			c.setUp(t)

			state, err := rpcSetLocalAccess(c.session, false)

			if c.refused == nil {
				require.NoError(t, err)
				assert.Equal(t, LocalAccess{Enabled: false, RemoteSession: true}, state)
				assert.True(t, storedConfig(t).LocalAccessDisabled)
				return
			}
			require.ErrorIs(t, err, c.refused)
			assert.True(t, state.Enabled)
			assert.False(t, config.LocalAccessDisabled)
		})
	}
}

func TestLocalAccessTurnsOnInAnySession(t *testing.T) {
	address := withLocalAccessGate(t)
	require.NoError(t, webGate.setLocalAccess(false))

	state, err := rpcSetLocalAccess(&Session{local: true}, true)
	require.NoError(t, err)
	assert.Equal(t, LocalAccess{Enabled: true}, state)
	assert.False(t, storedConfig(t).LocalAccessDisabled)

	body, err := answer(t, dialFrom(t, netip.MustParseAddr("127.0.0.1"), address))
	require.NoError(t, err)
	assert.Equal(t, "ok", body)
}

func TestTurningOnLocalAccessRewritesAStaleConfigFile(t *testing.T) {
	withLocalAccessGate(t)
	config.LocalAccessDisabled = true
	require.NoError(t, SaveConfig())
	config.LocalAccessDisabled = false

	require.NoError(t, setLocalAccess(nil, true))

	assert.False(t, storedConfig(t).LocalAccessDisabled)
}

func TestDisplayTurnsOnLocalAccess(t *testing.T) {
	address := withLocalAccessGate(t)
	require.NoError(t, webGate.setLocalAccess(false))

	turnOnLocalAccessOnDisplay()

	assert.False(t, config.LocalAccessDisabled)
	assert.False(t, storedConfig(t).LocalAccessDisabled)
	body, err := answer(t, dialFrom(t, netip.MustParseAddr("127.0.0.1"), address))
	require.NoError(t, err)
	assert.Equal(t, "ok", body)
}

func TestTheLastRemoteWayInIsKeptWhileLocalAccessIsOff(t *testing.T) {
	for name, c := range map[string]struct {
		setUp func(t *testing.T)
		calls map[string]func() error
		kept  func(t *testing.T)
	}{
		"Tailscale": {
			setUp: func(*testing.T) { withTailscaleLoggedIn() },
			calls: map[string]func() error{
				"turn off":              func() error { return rpcSetTailscaleEnabled(false) },
				"log in with a new key": func() error { return rpcLoginTailscale("tskey-auth-other") },
				"log out":               rpcLogoutTailscale,
				"change control server": func() error { return rpcSetTailscaleControlURL("") },
			},
			kept: func(t *testing.T) {
				assert.True(t, config.TailscaleEnabled)
				assert.Equal(t, "https://headscale.example.com", config.TailscaleControlURL)
			},
		},
		"NetBird": {
			setUp: func(*testing.T) { withNetbirdConnected() },
			calls: map[string]func() error{
				"turn off":          func() error { return rpcSetNetbirdEnabled(false) },
				"log in again":      func() error { return rpcLoginNetbird("") },
				"log out":           rpcLogoutNetbird,
				"change the server": func() error { return rpcSetNetbirdManagementURL("") },
			},
			kept: func(t *testing.T) {
				assert.True(t, config.NetbirdEnabled)
				assert.Equal(t, "https://netbird.example.com", config.NetbirdManagementURL)
			},
		},
		"WireGuard": {
			setUp: func(*testing.T) { withWireguardOn() },
			calls: map[string]func() error{
				"turn off": func() error {
					return rpcSetWireguardSettings(wireguard.Config{Addresses: []string{}, Peers: []wireguard.Peer{}})
				},
				"generate a new key": func() error { _, err := rpcGenerateWireguardKey(); return err },
			},
			kept: func(t *testing.T) {
				assert.True(t, config.WireguardConfig.Enabled)
				assert.Empty(t, config.WireguardConfig.PrivateKey)
			},
		},
		"JetKVM Cloud": {
			setUp: func(t *testing.T) {
				requests := withCloudAdopted(t)
				t.Cleanup(func() { assert.Empty(t, requests, "the cloud got a request") })
			},
			calls: map[string]func() error{
				"deregister":       rpcDeregisterDevice,
				"change cloud URL": func() error { return rpcSetCloudUrl("https://api.example.com", "https://app.example.com") },
			},
			kept: func(t *testing.T) {
				assert.Equal(t, "cloud-token", config.CloudToken)
				assert.NotEqual(t, "https://api.example.com", config.CloudURL)
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			withLocalAccessGate(t)
			c.setUp(t)
			config.LocalAccessDisabled = true

			for call, run := range c.calls {
				assert.ErrorIs(t, run(), errLastRemoteWay, call)
			}
			c.kept(t)
		})
	}
}

func TestARemoteWayInTurnsOffBesideAnother(t *testing.T) {
	t.Run("Tailscale beside the cloud", func(t *testing.T) {
		withLocalAccessGate(t)
		withTailscaleLoggedIn()
		withCloudAdopted(t)
		config.LocalAccessDisabled = true

		require.NoError(t, rpcSetTailscaleEnabled(false))
		assert.False(t, storedConfig(t).TailscaleEnabled)
	})

	t.Run("the cloud beside WireGuard", func(t *testing.T) {
		withLocalAccessGate(t)
		withWireguardOn()
		requests := withCloudAdopted(t)
		config.LocalAccessDisabled = true

		require.NoError(t, rpcDeregisterDevice())
		assert.Equal(t, "DELETE /devices/"+GetDeviceID(), <-requests)
		assert.Empty(t, storedConfig(t).CloudToken)
	})

	t.Run("the only way in while local access is on", func(t *testing.T) {
		withLocalAccessGate(t)
		withCloudAdopted(t)

		require.NoError(t, rpcDeregisterDevice())
		assert.Empty(t, storedConfig(t).CloudToken)
	})
}

func TestTheLastRemoteWayInSavesTheSameControlServer(t *testing.T) {
	withLocalAccessGate(t)
	withTailscaleLoggedIn()
	config.LocalAccessDisabled = true

	require.NoError(t, rpcSetTailscaleControlURL(" https://headscale.example.com/ "))
	assert.Equal(t, "https://headscale.example.com", storedConfig(t).TailscaleControlURL)
	assert.ErrorIs(t, rpcSetTailscaleControlURL("https://other.example.com"), errLastRemoteWay)
}

func TestLinkHoldsOnlyAddressesTheKernelHasOnThatLink(t *testing.T) {
	is := func(want string) func(netip.Addr) bool {
		return func(ip netip.Addr) bool { return ip.String() == want }
	}
	_, ok := linkHolds("lo", is("127.0.0.1"))
	assert.True(t, ok)
	_, ok = linkHolds("lo", is("100.64.0.9"))
	assert.False(t, ok)
	_, ok = linkHolds("no-such-link0", is("127.0.0.1"))
	assert.False(t, ok)
}

func TestANewCloudURLStopsCountingTheOldConnection(t *testing.T) {
	withLocalAccessGate(t)
	withTailscaleLoggedIn()
	withCloudAdopted(t)
	config.LocalAccessDisabled = true

	require.NoError(t, rpcSetCloudUrl("https://cloud.example.com", "https://app.example.com"))

	assert.ErrorIs(t, rpcSetTailscaleEnabled(false), errLastRemoteWay)
	assert.True(t, config.TailscaleEnabled)
}

func TestAWayInThatDoesNotWorkDoesNotCount(t *testing.T) {
	withLocalAccessGate(t)
	withTailscaleLoggedIn()
	requests := withCloudAdopted(t)
	cloudConnectionStateLock.Lock()
	cloudConnectionState = CloudConnectionStateDisconnected
	cloudConnectionStateLock.Unlock()
	withWireguardOn()
	wireguardUp = func() bool { return false }
	config.LocalAccessDisabled = true

	assert.ErrorIs(t, rpcSetTailscaleEnabled(false), errLastRemoteWay)
	assert.True(t, config.TailscaleEnabled)
	assert.Empty(t, requests)
}

func TestAWayInIsKeptWhenNoWayInCanBeConfirmed(t *testing.T) {
	withLocalAccessGate(t)
	config.TailscaleEnabled = true
	withWireguardOn()
	wireguardUp = func() bool { return false }
	config.LocalAccessDisabled = true

	assert.ErrorIs(t, rpcSetTailscaleEnabled(false), errLastRemoteWay)
	assert.True(t, config.TailscaleEnabled)
	assert.ErrorIs(t, rpcSetWireguardSettings(wireguard.Config{}), errLastRemoteWay)
	assert.True(t, storedWireguardConfig().Enabled)
}

func TestLoopbackOnlyIsRefusedWhileLocalAccessIsOff(t *testing.T) {
	withLocalAccessGate(t)
	withWireguardOn()
	config.LocalAccessDisabled = true

	assert.ErrorIs(t, rpcSetLocalLoopbackOnly(true), errLocalAccessOff)
	assert.False(t, config.LocalLoopbackOnly)
}
