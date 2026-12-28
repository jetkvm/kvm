package netbird

import (
	"context"
	"fmt"
	"net"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const storedLogin = `{"PrivateKey":"4ICLnqPAKOmdKbDR+dKkFSsAK4l2sQ3Xc8bXOsRmIHM="}`

func testOptions(t *testing.T, managementURL string) Options {
	t.Helper()
	previous := kernelModules
	kernelModules = nil
	t.Cleanup(func() { kernelModules = previous })
	return Options{
		StateDir:      t.TempDir(),
		ManagementURL: managementURL,
		LogOutput:     t.Output(),
		Logf:          t.Logf,
		OnChange:      func(Status) {},
	}
}

func unreachableServer(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	require.NoError(t, listener.Close())
	return "http://" + listener.Addr().String()
}

func TestNormalizeManagementURL(t *testing.T) {
	for input, want := range map[string]string{
		"":                                   "",
		"https://api.netbird.io:443/":        "",
		" https://API.netbird.io ":           "",
		"https://NetBird.example.com/":       "https://netbird.example.com",
		"http://192.168.1.10:8080":           "http://192.168.1.10:8080",
		"https://netbird.example.com:33073/": "https://netbird.example.com:33073",
		"http://[fe80::1%25eth0]:33073":      "http://[fe80::1%25eth0]:33073",
	} {
		got, err := NormalizeManagementURL(input)
		require.NoError(t, err, input)
		assert.Equal(t, want, got, input)
	}
	for _, input := range []string{
		"netbird.example.com",
		"ftp://netbird.example.com",
		"https://",
		"https://:443",
		"https://user@netbird.example.com",
		"https://netbird.example.com/management",
		"https://netbird.example.com/?a=b",
	} {
		_, err := NormalizeManagementURL(input)
		assert.Error(t, err, input)
	}
}

func TestServerAddressHasThePortOfTheScheme(t *testing.T) {
	for input, want := range map[string]string{
		"":                           "api.netbird.io:443",
		"https://nb.example.com":     "nb.example.com:443",
		"http://nb.example.com":      "nb.example.com:80",
		"http://[fd00::1]":           "[fd00::1]:80",
		"https://nb.example.com:444": "nb.example.com:444",
	} {
		address, _, err := serverAddress(input)
		require.NoError(t, err)
		assert.Equal(t, want, address)
	}
}

func TestNodeWithoutLoginAsksForOne(t *testing.T) {
	changes := make(chan Status, 1)
	opts := testOptions(t, "")
	opts.OnChange = func(status Status) { changes <- status }

	node := StartNode(opts, nil)
	defer node.Close()

	assert.Equal(t, StateNeedsLogin, (<-changes).State)
	assert.Equal(t, StateNeedsLogin, node.Status().State)
	assert.False(t, node.Status().HasStoredState)
}

func TestNodeReportsItsStoredLoginWhileItCannotConnect(t *testing.T) {
	changes := make(chan Status, 8)
	opts := testOptions(t, "http://[")
	opts.OnChange = func(status Status) { changes <- status }
	require.NoError(t, os.WriteFile(configPath(opts.StateDir), []byte(storedLogin), 0o600))

	node := StartNode(opts, nil)
	defer node.Close()
	assert.True(t, node.Status().HasStoredState, "before the first attempt ends")

	select {
	case failed := <-changes:
		assert.Equal(t, StateConnecting, failed.State)
		assert.NotEmpty(t, failed.Error)
		assert.True(t, failed.HasStoredState, "after a failed attempt")
	case <-time.After(5 * time.Second):
		t.Fatal("the node did not report the failed attempt")
	}
}

func TestNodeAsksForALoginWhenTheStoredOneIsDamaged(t *testing.T) {
	changes := make(chan Status, 1)
	opts := testOptions(t, "")
	opts.OnChange = func(status Status) { changes <- status }
	require.NoError(t, os.WriteFile(configPath(opts.StateDir), []byte(storedLogin[:20]), 0o600))

	node := StartNode(opts, nil)
	defer node.Close()
	assert.Equal(t, StateNeedsLogin, (<-changes).State)

	require.NoError(t, prepareConfig(opts.StateDir))
	fresh, err := os.ReadFile(configPath(opts.StateDir))
	require.NoError(t, err)
	assert.JSONEq(t, `{"DisableDNS":true}`, string(fresh))
}

func TestNodeStopsWhileItsServerDoesNotAnswer(t *testing.T) {
	opts := testOptions(t, unreachableServer(t))
	require.NoError(t, os.WriteFile(configPath(opts.StateDir), []byte(storedLogin), 0o600))
	node := StartNode(opts, nil)

	closed := make(chan struct{})
	go func() {
		node.Close()
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("the node did not stop")
	}
	assert.Equal(t, StateConnecting, node.Status().State)
}

func TestFailedSetupKeyKeepsTheStoredLogin(t *testing.T) {
	opts := testOptions(t, unreachableServer(t))
	require.NoError(t, os.WriteFile(configPath(opts.StateDir), []byte(storedLogin), 0o600))

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	require.Error(t, Register(ctx, opts, "6F9619FF-8B86-D011-B42D-00CF4FC964FF"))

	stored, err := os.ReadFile(configPath(opts.StateDir))
	require.NoError(t, err)
	assert.Equal(t, storedLogin, string(stored))
	entries, err := os.ReadDir(opts.StateDir)
	require.NoError(t, err)
	assert.Len(t, entries, 1)
}

func TestLogoutRemovesTheLoginWhenTheServerDoesNotAnswer(t *testing.T) {
	opts := testOptions(t, unreachableServer(t))
	require.NoError(t, os.WriteFile(configPath(opts.StateDir), []byte(storedLogin), 0o600))

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	require.Error(t, Logout(ctx, opts))
	assert.NoDirExists(t, opts.StateDir)
}

func TestBrowserLoginShowsUserCodeWithBothVerificationLinks(t *testing.T) {
	const base = "https://login.example.com/device"
	const complete = base + "?user_code=WDJB-MJHT"
	for _, tc := range []struct{ name, prefilled, want string }{
		{"manual", "", base},
		{"prefilled", complete, complete},
	} {
		t.Run(tc.name, func(t *testing.T) {
			login := &BrowserLogin{device: &oauth2.DeviceAuthResponse{
				UserCode:                "WDJB-MJHT",
				DeviceCode:              "private-device-code",
				VerificationURI:         base,
				VerificationURIComplete: tc.prefilled,
			}}
			node := StartNode(testOptions(t, ""), login)
			defer node.Close()
			status := node.Status()
			assert.Equal(t, StateNeedsLogin, status.State)
			assert.Equal(t, tc.want, status.LoginURL)
			assert.Equal(t, "WDJB-MJHT", status.LoginCode)
		})
	}
}

func TestOnlyARefusalOfTheServerNeedsANewLogin(t *testing.T) {
	assert.True(t, loginRefused(fmt.Errorf("login: %w", status.Error(codes.PermissionDenied, "peer login has expired"))))
	assert.False(t, loginRefused(fmt.Errorf("login: %w", status.Error(codes.Unavailable, "no route to host"))))
	assert.False(t, loginRefused(context.DeadlineExceeded))
	assert.False(t, loginRefused(nil))
}
