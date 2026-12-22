package tailscale

import (
	"errors"
	"net/netip"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"tailscale.com/net/tsaddr"
	"tailscale.com/tstest/integration/testcontrol"
	"tailscale.com/types/logger"
)

func startExitNode(t *testing.T, control *testcontrol.Server, link *testLink) *Node {
	t.Helper()
	node, err := StartNode(NodeOptions{
		StateDir:   t.TempDir(),
		Hostname:   "jetkvm-test",
		ControlURL: control.HTTPTestServer.URL,
		ExitNode:   true,
		OpenLink:   link.open,
		Logf:       t.Logf,
		Debugf:     logger.Discard,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = node.Close() })
	return node
}

func offeredRoutes(control *testcontrol.Server) []netip.Prefix {
	nodes := control.AllNodes()
	if len(nodes) != 1 {
		return nil
	}
	return nodes[0].Hostinfo.RoutableIPs().AsSlice()
}

func waitForOfferedRoutes(t *testing.T, control *testcontrol.Server, want []netip.Prefix) {
	t.Helper()
	require.Eventually(t, func() bool {
		return assert.ObjectsAreEqual(want, offeredRoutes(control))
	}, 10*time.Second, 20*time.Millisecond, "control has %v", offeredRoutes(control))
}

func TestExitNodeSetBeforeLoginIsOfferedAndReportsApproval(t *testing.T) {
	control := startTestControl(t)
	link := &testLink{}
	node := startExitNode(t, control, link)

	connected := login(t, control, node)
	waitForOfferedRoutes(t, control, tsaddr.ExitRoutes())
	assert.True(t, link.forwards())
	require.NotNil(t, connected.ExitNode)
	assert.True(t, connected.ExitNode.Enabled)
	assert.False(t, connected.ExitNode.Approved)

	control.SetSubnetRoutes(control.AllNodes()[0].Key, tsaddr.ExitRoutes())
	waitForStatus(t, node, "the approval of the exit node", func(status *Status) bool {
		return status.ExitNode != nil && status.ExitNode.Approved
	})

	require.NoError(t, node.Close())
	assert.False(t, link.forwards())
}

func TestExitNodeTurnsOnAndOffWhileConnected(t *testing.T) {
	control := startTestControl(t)
	control.RequireAuth = false
	link := &testLink{}
	node := startTestNode(t, control, t.TempDir(), "", link)
	waitForStatus(t, node, "the node to connect", running)
	control.SetSubnetRoutes(control.AllNodes()[0].Key, tsaddr.ExitRoutes())

	require.NoError(t, node.SetExitNode(true))
	waitForOfferedRoutes(t, control, tsaddr.ExitRoutes())
	assert.True(t, link.forwards())
	waitForStatus(t, node, "the approval of the exit node", func(status *Status) bool {
		return status.ExitNode != nil && status.ExitNode.Approved
	})

	require.NoError(t, node.SetExitNode(false))
	waitForOfferedRoutes(t, control, nil)
	assert.False(t, link.forwards())
	status := node.Status()
	require.NotNil(t, status.ExitNode)
	assert.False(t, status.ExitNode.Enabled)
	assert.False(t, status.ExitNode.Approved, "routes that control still lists must not count once the exit node is off")
}

func TestExitNodeIsNotOfferedWhenForwardingFails(t *testing.T) {
	control := startTestControl(t)
	control.RequireAuth = false
	link := &testLink{forwardingErr: errors.New("no NAT in this kernel")}
	node := startExitNode(t, control, link)

	connected := waitForStatus(t, node, "the node to connect", running)
	require.NotNil(t, connected.ExitNode)
	assert.False(t, connected.ExitNode.Enabled)
	assert.Contains(t, connected.ExitNode.Error, "no NAT in this kernel")
	assert.Empty(t, offeredRoutes(control))

	require.ErrorContains(t, node.SetExitNode(true), "no NAT in this kernel")
	assert.Empty(t, node.Status().ExitNode.Error, "the caller of a failed change gets the error")
	assert.Empty(t, offeredRoutes(control))
}
