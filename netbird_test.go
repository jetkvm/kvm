package kvm

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/jetkvm/kvm/internal/netbird"
	"github.com/stretchr/testify/require"
)

func TestNetbirdStatusDuringBrowserLogin(t *testing.T) {
	// Accept the connection but never reply, as a slow management server would.
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	require.NoError(t, err)
	defer listener.Close()
	require.NoError(t, listener.SetDeadline(time.Now().Add(5*time.Second)))
	previousConfig, previousPath := config, netbirdStatePath
	defaults := getDefaultConfig()
	config = &defaults
	config.NetbirdEnabled = true
	config.NetbirdManagementURL = "http://" + listener.Addr().String()
	netbirdStatePath = t.TempDir()

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	done := make(chan error, 1)
	go func() { done <- loginNetbird(ctx, "") }()
	defer func() {
		cancel()
		<-done
		netbirdMu.Lock()
		defer netbirdMu.Unlock()
		stopNetbirdLocked()
		config, netbirdStatePath = previousConfig, previousPath
	}()
	conn, err := listener.Accept()
	require.NoError(t, err)
	defer conn.Close()
	result := make(chan netbird.Status, 1)
	go func() {
		status, _ := rpcGetNetbirdStatus()
		result <- status
	}()
	select {
	case status := <-result:
		require.True(t, status.Enabled)
		require.Equal(t, netbird.StateConnecting, status.State)
		require.Equal(t, config.NetbirdManagementURL, status.ManagementURL)
	case <-time.After(time.Second):
		t.Fatal("status read waited for the login request")
	}
}
