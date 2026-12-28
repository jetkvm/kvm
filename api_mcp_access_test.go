package kvm

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/jetkvm/kvm/internal/native"
)

func TestMCPPauseKeepsScriptAccessAndExistingTokens(t *testing.T) {
	at := setupAPIAccessTest(t)
	agent, err := rpcCreateAPIToken("agent", "view", "codex", 0)
	if err != nil {
		t.Fatal(err)
	}
	script := at.token("admin", 0)
	const list = `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	if got := at.mcp(agent.Token, list); got.status != http.StatusOK || len(got.Result.Tools) != 2 {
		t.Fatalf("initial view access: status %d, tools %v", got.status, got.toolNames())
	}

	if err := rpcSetMCPEnabled(false); err != nil {
		t.Fatal(err)
	}
	if state := rpcGetAPIAccess(); !state.Enabled || state.MCPEnabled {
		t.Fatalf("after pause: API %v, MCP %v", state.Enabled, state.MCPEnabled)
	}
	for _, body := range []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize"}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		list,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"screenshot","arguments":{}}}`,
	} {
		for client, secret := range map[string]string{"agent": agent.Token, "script": script} {
			got := at.mcp(secret, body)
			if got.status != http.StatusForbidden || got.Error.Code != apiErrDisabled {
				t.Fatalf("paused MCP, %s %s: status %d, code %d", client, body, got.status, got.Error.Code)
			}
		}
	}
	if got := at.call("Bearer "+agent.Token, "getDeviceID"); got.status != http.StatusForbidden || got.Error.Code != apiErrDisabled {
		t.Errorf("agent RPC while paused: status %d, code %d", got.status, got.Error.Code)
	}
	// A malformed region keeps the test independent of video hardware even if access is granted.
	req := httptest.NewRequest(http.MethodGet, "/api/screenshot?region=invalid", nil)
	req.Header.Set("Authorization", "Bearer "+agent.Token)
	rec := httptest.NewRecorder()
	at.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("agent screenshot while paused: status %d", rec.Code)
	}
	if got := at.call("Bearer "+script, "getDeviceID"); got.status != http.StatusOK || got.Result != GetDeviceID() {
		t.Errorf("script RPC while paused: status %d, result %v", got.status, got.Result)
	}
	if got := at.call("Bearer "+script, "setMcpEnabled"); got.status != http.StatusForbidden || got.Error.Code != apiErrForbidden {
		t.Errorf("the toggle must be web UI only: status %d, code %d", got.status, got.Error.Code)
	}

	if err := rpcSetMCPEnabled(true); err != nil {
		t.Fatal(err)
	}
	if got := at.mcp(agent.Token, list); got.status != http.StatusOK || len(got.Result.Tools) != 2 {
		t.Errorf("same view token after resume: status %d, tools %v", got.status, got.toolNames())
	}
}

func TestMCPAccessFollowsGlobalSwitchAndRemembersPause(t *testing.T) {
	at := setupAPIAccessTest(t)
	script := at.token("view", 0)
	for _, enabled := range []bool{true, false} {
		if err := rpcSetMCPEnabled(enabled); err != nil {
			t.Fatal(err)
		}
		if err := rpcSetAPIAccessEnabled(false); err != nil {
			t.Fatal(err)
		}
		if err := rpcSetMCPEnabled(true); err == nil {
			t.Fatal("enabled MCP while global access was off")
		}
		if state := rpcGetAPIAccess(); state.Enabled || state.MCPEnabled {
			t.Fatalf("global access off: API %v, MCP %v", state.Enabled, state.MCPEnabled)
		}
		if got := at.call("Bearer "+script, "getDeviceID"); got.Error.Code != apiErrDisabled {
			t.Fatalf("script RPC with global access off: code %d", got.Error.Code)
		}
		if err := rpcSetAPIAccessEnabled(true); err != nil {
			t.Fatal(err)
		}
		if rpcGetAPIAccess().MCPEnabled != enabled {
			t.Errorf("global switch did not restore MCP enabled=%v", enabled)
		}
	}
}

func TestMCPResumeDoesNotReleasePersonControl(t *testing.T) {
	at := setupAPIAccessTest(t)
	session := usePersonSession(t)
	script := at.token("control", 0)
	if err := rpcSetPersonControl(session, true); err != nil {
		t.Fatal(err)
	}
	if err := rpcSetMCPEnabled(false); err != nil {
		t.Fatal(err)
	}
	if err := rpcSetMCPEnabled(true); err != nil {
		t.Fatal(err)
	}
	if state := rpcGetAPIAccess(); !state.PersonControl || !state.MCPEnabled {
		t.Fatalf("after MCP resume: person control %v, MCP %v", state.PersonControl, state.MCPEnabled)
	}
	calls := at.stub("testInput", RPCHandler{Role: APIRoleControl, Input: true})
	if got := at.call("Bearer "+script, "testInput"); got.Error.Code != apiErrHumanInput || *calls != 0 {
		t.Errorf("input while a person has control: code %d, calls %d", got.Error.Code, *calls)
	}
}

func TestMCPAccessPersistsAndRollsBackOnSaveFailure(t *testing.T) {
	setupAPIAccessTest(t)
	if !rpcGetAPIAccess().MCPEnabled {
		t.Fatal("an existing configuration with API access enabled should still allow MCP")
	}
	if err := rpcSetMCPEnabled(false); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	var saved Config
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	config.APIAccess = saved.APIAccess
	if state := rpcGetAPIAccess(); !state.Enabled || state.MCPEnabled {
		t.Fatalf("after reload: API %v, MCP %v", state.Enabled, state.MCPEnabled)
	}
	previousSave := apiSaveConfig
	t.Cleanup(func() { apiSaveConfig = previousSave })
	apiSaveConfig = func() error { return errors.New("save failed") }
	if err := rpcSetMCPEnabled(true); err == nil || rpcGetAPIAccess().MCPEnabled {
		t.Fatal("failed save did not preserve the MCP pause")
	}
}

type mcpTestCapture struct {
	native.NativeInterface
	onCapture func()
}

func (c mcpTestCapture) VideoSnapshot(native.SnapshotOptions) (*native.Snapshot, error) {
	c.onCapture()
	return &native.Snapshot{Width: 640, Height: 480, JPEG: []byte("pending frame")}, nil
}

func TestMCPPauseDiscardsPendingScreenshots(t *testing.T) {
	at := setupAPIAccessTest(t)
	agent, err := rpcCreateAPIToken("agent", "view", "other", 0)
	if err != nil {
		t.Fatal(err)
	}
	script := at.token("view", 0)
	previous := nativeInstance
	t.Cleanup(func() { nativeInstance = previous })
	// Toggle during capture, after authorization but before sending the image.
	nativeInstance = mcpTestCapture{onCapture: func() {
		if err := rpcSetMCPEnabled(false); err != nil {
			t.Fatal(err)
		}
		if err := rpcSetMCPEnabled(true); err != nil {
			t.Fatal(err)
		}
	}}
	got := at.mcpTool(script, "screenshot", `{}`)
	if got.status != http.StatusForbidden || got.Error.Code != apiErrDisabled || len(got.Result.Content) != 0 {
		t.Fatalf("pending MCP screenshot: status %d, code %d, content %v", got.status, got.Error.Code, got.Result.Content)
	}
	for _, tc := range []struct {
		secret string
		status int
	}{{agent.Token, http.StatusForbidden}, {script, http.StatusOK}} {
		req := httptest.NewRequest(http.MethodGet, "/api/screenshot", nil)
		req.Header.Set("Authorization", "Bearer "+tc.secret)
		rec := httptest.NewRecorder()
		at.router.ServeHTTP(rec, req)
		if rec.Code != tc.status || (rec.Body.String() == "pending frame") != (tc.status == http.StatusOK) {
			t.Fatalf("pending HTTP screenshot: status %d, body %s", rec.Code, rec.Body.String())
		}
	}
}

func TestMCPPauseClosesStreamOpenedWithScriptToken(t *testing.T) {
	at := setupAPIAccessTest(t)
	closeAPIStreamsAfterTest(t)
	previousOpen := apiTerminalStream.open
	t.Cleanup(func() { apiTerminalStream.open = previousOpen })
	apiTerminalStream.open = func(s *apiStreamSession) error {
		s.maxWait = 0
		return nil
	}
	script := at.token("control", 0)
	if got := at.mcpTool(script, "terminal", `{}`); got.Result.IsError || got.Error.Code != 0 {
		t.Fatalf("opening terminal: code %d, text %q", got.Error.Code, got.text())
	}
	session := apiTerminalStream.session.Load()
	if session == nil {
		t.Fatal("terminal did not open")
	}
	_, _ = session.Write([]byte("previous output"))
	if err := rpcSetMCPEnabled(false); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the MCP terminal to close", func() bool {
		ended, _ := session.endState()
		return ended != ""
	})
	if got := at.call("Bearer "+script, "getDeviceID"); got.status != http.StatusOK {
		t.Errorf("the script lost HTTP access: status %d", got.status)
	}
	if err := rpcSetMCPEnabled(true); err != nil {
		t.Fatal(err)
	}
	got := at.mcpTool(script, "terminal", `{}`)
	if got.status != http.StatusOK || got.Result.IsError || apiTerminalStream.session.Load() == session || strings.Contains(got.text(), "previous output") {
		t.Fatalf("expected a fresh terminal session, got %q", got.text())
	}
}
