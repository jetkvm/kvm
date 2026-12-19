package kvm

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jetkvm/kvm/internal/hidrpc"
)

type apiAccessTest struct {
	t      *testing.T
	router *gin.Engine
	now    time.Time
}

type apiTestResponse struct {
	status int
	Result any `json:"result"`
	Error  struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func setupAPIAccessTest(t *testing.T) *apiAccessTest {
	t.Helper()

	previousConfig, previousPath, previousNow := config, configPath, apiNow
	previousRelease := releaseHeldInput
	releaseHeldInput = func() {}
	previousHandlers := make(map[string]RPCHandler, len(rpcHandlers))
	for name, handler := range rpcHandlers {
		previousHandlers[name] = handler
	}
	config = &Config{APIAccess: APIAccessConfig{Enabled: true}, ExtraHostnames: []string{"example.com"}}
	configPath = filepath.Join(t.TempDir(), "kvm_config.json")
	at := &apiAccessTest{t: t, now: time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)}
	apiNow = func() time.Time { return at.now }
	lastHumanInput.Store(nil)
	t.Cleanup(func() {
		config, configPath, apiNow = previousConfig, previousPath, previousNow
		releaseHeldInput = previousRelease
		rpcHandlers = previousHandlers
		lastHumanInput.Store(nil)
		apiLastUsed = map[string]time.Time{}
	})
	at.router = setupRouter()
	return at
}

func usePersonSession(t *testing.T) *Session {
	t.Helper()
	previousSession, previousRelease := currentSession, releaseHeldInput
	currentSession, releaseHeldInput = nil, func() {}
	t.Cleanup(func() {
		personControlBy.Store(nil)
		currentSession, releaseHeldInput = previousSession, previousRelease
	})
	session := newInputTestSession(t)
	takeOverCurrentSession(session)
	return session
}

func (at *apiAccessTest) token(role string, expiresInDays int) string {
	at.t.Helper()
	created, err := rpcCreateAPIToken("test-"+role, role, "api", expiresInDays)
	if err != nil {
		at.t.Fatal(err)
	}
	return created.Token
}

func (at *apiAccessTest) call(authorization, method string) apiTestResponse {
	at.t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/rpc", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"`+method+`"}`))
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	rec := httptest.NewRecorder()
	at.router.ServeHTTP(rec, req)
	response := apiTestResponse{status: rec.Code}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		at.t.Fatalf("response is not JSON: %s", rec.Body.String())
	}
	return response
}

func (at *apiAccessTest) stub(method string, handler RPCHandler) *int {
	calls := 0
	handler.Func = func() error {
		calls++
		return nil
	}
	rpcHandlers[method] = handler
	return &calls
}

func TestAPITokenAuthentication(t *testing.T) {
	at := setupAPIAccessTest(t)
	secret := at.token("view", 0)

	if got := at.call("Bearer "+secret, "getDeviceID"); got.status != http.StatusOK || got.Result != GetDeviceID() {
		t.Fatalf("valid token: got status %d result %v", got.status, got.Result)
	}
	for name, authorization := range map[string]string{
		"no header":    "",
		"wrong scheme": "Basic " + secret,
		"wrong token":  "Bearer jk_" + strings.Repeat("0", 48),
		"token prefix": "Bearer " + secret[:len(secret)-1],
	} {
		if got := at.call(authorization, "getDeviceID"); got.status != http.StatusUnauthorized || got.Error.Code != apiErrUnauthorized {
			t.Errorf("%s: got status %d code %d", name, got.status, got.Error.Code)
		}
	}

	config.APIAccess.Enabled = false
	if got := at.call("Bearer "+secret, "getDeviceID"); got.status != http.StatusForbidden || got.Error.Code != apiErrDisabled {
		t.Fatalf("access off: got status %d code %d", got.status, got.Error.Code)
	}
}

func TestAPITokenSecretIsNotStored(t *testing.T) {
	at := setupAPIAccessTest(t)
	secret := at.token("admin", 0)

	saved, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(saved), secret) {
		t.Fatal("the config file contains the token")
	}
	state, err := json.Marshal(rpcGetAPIAccess())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(state), secret) || strings.Contains(string(state), hashAPIToken(secret)) {
		t.Fatal("the token list for the web UI contains the token or its hash")
	}
}

func TestAPIRoles(t *testing.T) {
	at := setupAPIAccessTest(t)
	viewCalls := at.stub("testView", RPCHandler{Role: APIRoleView})
	controlCalls := at.stub("testControl", RPCHandler{Role: APIRoleControl})
	unlistedCalls := at.stub("testUnlisted", RPCHandler{})
	webUICalls := at.stub("testWebUI", RPCHandler{Role: APIRoleWebUI})
	methods := []string{"testView", "testControl", "testUnlisted", "testWebUI"}
	calls := []*int{viewCalls, controlCalls, unlistedCalls, webUICalls}

	for role, allowed := range map[string]int{"view": 1, "control": 2, "admin": 3} {
		secret := at.token(role, 0)
		for i, method := range methods {
			before := *calls[i]
			got := at.call("Bearer "+secret, method)
			if i < allowed {
				if got.status != http.StatusOK || got.Error.Code != 0 || *calls[i] != before+1 {
					t.Errorf("%s token, %s: got status %d code %d, handler ran %d times", role, method, got.status, got.Error.Code, *calls[i]-before)
				}
				continue
			}
			if got.status != http.StatusForbidden || got.Error.Code != apiErrForbidden || *calls[i] != before {
				t.Errorf("%s token, %s: got status %d code %d, handler ran %d times", role, method, got.status, got.Error.Code, *calls[i]-before)
			}
		}
	}
}

func TestAdminTokenCannotManageAccess(t *testing.T) {
	at := setupAPIAccessTest(t)
	secret := at.token("admin", 0)

	for _, method := range []string{"getApiAccess", "setApiAccessEnabled", "setPersonControl", "createApiToken", "revokeApiToken", "setSSHKeyState", "setDevModeState"} {
		got := at.call("Bearer "+secret, method)
		if got.status != http.StatusForbidden || got.Error.Code != apiErrForbidden {
			t.Errorf("%s: got status %d code %d", method, got.status, got.Error.Code)
		}
	}
}

func TestAPITokenExpiry(t *testing.T) {
	at := setupAPIAccessTest(t)
	secret := at.token("view", 7)

	at.now = at.now.Add(7*24*time.Hour - time.Second)
	if got := at.call("Bearer "+secret, "getDeviceID"); got.status != http.StatusOK {
		t.Fatalf("one second before expiry: got status %d", got.status)
	}
	at.now = at.now.Add(time.Second)
	got := at.call("Bearer "+secret, "getDeviceID")
	if got.status != http.StatusUnauthorized || !strings.Contains(got.Error.Message, "expired") {
		t.Fatalf("at expiry: got status %d message %q", got.status, got.Error.Message)
	}

	if _, err := rpcCreateAPIToken("far", "view", "api", apiTokenMaxExpiryDays+1); err == nil {
		t.Errorf("a token with an expiry of %d days was created", apiTokenMaxExpiryDays+1)
	}
}

func TestTokenTypingStops(t *testing.T) {
	setupAPIAccessTest(t)
	session := usePersonSession(t)
	defer cancelKeyboardMacro()
	typing := make([]hidrpc.KeyboardMacroStep, 300)
	for i := range typing {
		keys := make([]byte, hidrpc.HidKeyBufferSize)
		keys[0] = 4
		typing[i] = hidrpc.KeyboardMacroStep{Keys: keys, Delay: 10}
	}
	created, err := rpcCreateAPIToken("typist", "control", "api", 0)
	if err != nil {
		t.Fatal(err)
	}
	short, err := rpcCreateAPIToken("short", "control", "api", 1)
	if err != nil {
		t.Fatal(err)
	}
	expire := func() {
		apiAccessMu.Lock()
		defer apiAccessMu.Unlock()
		past := apiNow().Add(-time.Second)
		for i := range config.APIAccess.Tokens {
			if config.APIAccess.Tokens[i].ID == short.ID {
				config.APIAccess.Tokens[i].ExpiresAt = &past
			}
		}
	}
	stoppedWith := func(code int) func(error) bool {
		return func(err error) bool {
			var apiErr *apiError
			return errors.As(err, &apiErr) && apiErr.Code == code
		}
	}

	for _, tt := range []struct {
		name    string
		id      string
		act     func()
		stopped func(error) bool
	}{
		{"a person types", created.ID, recordHumanInput, stoppedWith(apiErrHumanInput)},
		{"a person takes control", created.ID, func() { _ = rpcSetPersonControl(session, true) }, func(err error) bool {
			return stoppedWith(apiErrHumanInput)(err) && strings.Contains(err.Error(), "selects Resume")
		}},
		{"a person turns API access off", created.ID, func() { _ = rpcSetAPIAccessEnabled(false) }, stoppedWith(apiErrDisabled)},
		{"the token expires", short.ID, expire, func(err error) bool { return err != nil && strings.Contains(err.Error(), "expired") }},
		{"a person revokes the token", created.ID, func() { _ = rpcRevokeAPIToken(created.ID) }, stoppedWith(apiErrUnauthorized)},
	} {
		lastHumanInput.Store(nil)
		if err := errors.Join(rpcSetPersonControl(session, false), rpcSetAPIAccessEnabled(true)); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- executeTokenKeyboardMacro(&APIToken{ID: tt.id}, typing) }()
		waitForRegisteredMacro(t)
		time.Sleep(30 * time.Millisecond)

		tt.act()
		select {
		case err := <-done:
			if !tt.stopped(err) {
				t.Errorf("%s: typing ended with %v", tt.name, err)
			}
		case <-time.After(time.Second):
			t.Errorf("%s: the token kept typing", tt.name)
			cancelKeyboardMacro()
			<-done
		}
	}

	lastHumanInput.Store(nil)
	if err := executeTokenKeyboardMacro(&APIToken{ID: created.ID}, typing); !stoppedWith(apiErrUnauthorized)(err) {
		t.Errorf("typing that starts after the revoke of its token ended with %v", err)
	}
}

func TestTokenTypingDoesNotStopARunningMacro(t *testing.T) {
	setupAPIAccessTest(t)
	created, err := rpcCreateAPIToken("typist", "control", "api", 0)
	if err != nil {
		t.Fatal(err)
	}
	paste := registerKeyboardMacro(nil, 0, keyboardAdmission.Load())
	defer paste.finish()

	err = executeTokenKeyboardMacro(&APIToken{ID: created.ID}, slowMacro())
	var apiErr *apiError
	if !errors.As(err, &apiErr) || apiErr.Code != apiErrHumanInput {
		t.Errorf("typing during a macro of a person ended with %v", err)
	}
	if paste.ctx.Err() != nil {
		t.Error("the macro of the person was canceled")
	}
}

func TestAPIHandlerGetsTheCallingToken(t *testing.T) {
	at := setupAPIAccessTest(t)
	rpcHandlers["testCaller"] = RPCHandler{
		Func: func(_ *Session, token *APIToken) string { return string(token.Role) },
		Role: APIRoleView,
	}
	for _, role := range []string{"view", "admin"} {
		if got := at.call("Bearer "+at.token(role, 0), "testCaller"); got.Result != role {
			t.Errorf("%s token: the handler got %v", role, got.Result)
		}
	}
}

func TestPersonControlBlocksTokenInputUntilResume(t *testing.T) {
	at := setupAPIAccessTest(t)
	session := usePersonSession(t)
	inputCalls := at.stub("testInput", RPCHandler{Role: APIRoleControl, Input: true})
	readCalls := at.stub("testRead", RPCHandler{Role: APIRoleView})
	secret := at.token("control", 0)

	if err := rpcSetPersonControl(session, true); err != nil {
		t.Fatal(err)
	}
	at.now = at.now.Add(time.Hour)
	got := at.call("Bearer "+secret, "testInput")
	if got.status != http.StatusConflict || got.Error.Code != apiErrHumanInput || !strings.Contains(got.Error.Message, "selects Resume") || *inputCalls != 0 {
		t.Fatalf("input while a person has control: got status %d code %d message %q, handler ran %d times", got.status, got.Error.Code, got.Error.Message, *inputCalls)
	}
	if got := at.call("Bearer "+secret, "testRead"); got.status != http.StatusOK || *readCalls != 1 {
		t.Fatalf("read while a person has control: got status %d, handler ran %d times", got.status, *readCalls)
	}
	if !rpcGetAPIAccess().PersonControl {
		t.Fatal("the web UI does not see that a person has control")
	}

	if err := rpcSetPersonControl(session, false); err != nil {
		t.Fatal(err)
	}
	if got := at.call("Bearer "+secret, "testInput"); got.status != http.StatusOK || *inputCalls != 1 {
		t.Fatalf("input after Resume: got status %d code %d, handler ran %d times", got.status, got.Error.Code, *inputCalls)
	}
	if rpcGetAPIAccess().PersonControl {
		t.Fatal("the web UI sees person control after Resume")
	}
}

func TestPersonControlEndsWithItsSession(t *testing.T) {
	for name, end := range map[string]func(t *testing.T, holder *Session){
		"the session ends":                func(_ *testing.T, holder *Session) { endSessionInput(holder) },
		"the session closes":              func(_ *testing.T, holder *Session) { holder.close() },
		"another session takes its place": func(t *testing.T, _ *Session) { takeOverCurrentSession(newInputTestSession(t)) },
	} {
		t.Run(name, func(t *testing.T) {
			at := setupAPIAccessTest(t)
			holder := usePersonSession(t)
			inputCalls := at.stub("testInput", RPCHandler{Role: APIRoleControl, Input: true})
			secret := at.token("control", 0)
			if err := rpcSetPersonControl(holder, true); err != nil {
				t.Fatal(err)
			}
			if got := at.call("Bearer "+secret, "testInput"); got.Error.Code != apiErrHumanInput {
				t.Fatalf("input while a person has control: got status %d code %d", got.status, got.Error.Code)
			}

			end(t, holder)
			if got := at.call("Bearer "+secret, "testInput"); got.status != http.StatusOK || *inputCalls != 1 {
				t.Fatalf("input after the session of the person was gone: got status %d code %d", got.status, got.Error.Code)
			}
			if rpcGetAPIAccess().PersonControl {
				t.Fatal("the web UI sees person control with no session that holds it")
			}
		})
	}
}

func TestReplacedSessionCannotTakeOrReleasePersonControl(t *testing.T) {
	at := setupAPIAccessTest(t)
	old := usePersonSession(t)
	inputCalls := at.stub("testInput", RPCHandler{Role: APIRoleControl, Input: true})
	secret := at.token("control", 0)
	current := newInputTestSession(t)
	takeOverCurrentSession(current)

	if err := rpcSetPersonControl(old, true); err == nil {
		t.Error("a replaced session took control")
	}
	if got := at.call("Bearer "+secret, "testInput"); got.status != http.StatusOK || *inputCalls != 1 {
		t.Fatalf("input after a replaced session tried to take control: got status %d code %d", got.status, got.Error.Code)
	}

	if err := rpcSetPersonControl(current, true); err != nil {
		t.Fatal(err)
	}
	if err := rpcSetPersonControl(old, false); err == nil {
		t.Error("a replaced session released the control of the current session")
	}
	endSessionInput(old)
	if got := at.call("Bearer "+secret, "testInput"); got.Error.Code != apiErrHumanInput || *inputCalls != 1 {
		t.Fatalf("input after a replaced session tried to release control: got status %d code %d, handler ran %d times", got.status, got.Error.Code, *inputCalls)
	}
}

func TestAPIRevokedTokenStopsWorking(t *testing.T) {
	at := setupAPIAccessTest(t)
	keep, revoke := at.token("view", 0), at.token("control", 0)

	if err := rpcRevokeAPIToken(config.APIAccess.Tokens[1].ID); err != nil {
		t.Fatal(err)
	}
	if got := at.call("Bearer "+revoke, "getDeviceID"); got.status != http.StatusUnauthorized {
		t.Fatalf("revoked token: got status %d", got.status)
	}
	if got := at.call("Bearer "+keep, "getDeviceID"); got.status != http.StatusOK {
		t.Fatalf("other token: got status %d", got.status)
	}
}

func TestAPIInputWaitsForPerson(t *testing.T) {
	at := setupAPIAccessTest(t)
	inputCalls := at.stub("testInput", RPCHandler{Role: APIRoleControl, Input: true})
	readCalls := at.stub("testRead", RPCHandler{Role: APIRoleView})
	secret := at.token("control", 0)

	recordHumanInput()
	at.now = at.now.Add(apiHumanInputHold - time.Millisecond)
	if got := at.call("Bearer "+secret, "testInput"); got.status != http.StatusConflict || got.Error.Code != apiErrHumanInput || *inputCalls != 0 {
		t.Fatalf("input after a person: got status %d code %d, handler ran %d times", got.status, got.Error.Code, *inputCalls)
	}
	if got := at.call("Bearer "+secret, "testRead"); got.status != http.StatusOK || *readCalls != 1 {
		t.Fatalf("read after a person: got status %d, handler ran %d times", got.status, *readCalls)
	}
	at.now = at.now.Add(time.Millisecond)
	if got := at.call("Bearer "+secret, "testInput"); got.status != http.StatusOK || *inputCalls != 1 {
		t.Fatalf("input after the hold: got status %d, handler ran %d times", got.status, *inputCalls)
	}
}

func TestPersonMouseMoveExtendsTheHoldButDoesNotStartIt(t *testing.T) {
	at := setupAPIAccessTest(t)
	inputCalls := at.stub("testInput", RPCHandler{Role: APIRoleControl, Input: true})
	secret := at.token("control", 0)
	input := func() apiTestResponse { return at.call("Bearer "+secret, "testInput") }

	if got := input(); got.status != http.StatusOK {
		t.Fatalf("first input: got status %d", got.status)
	}
	recordHumanMouseReport(0)
	if got := input(); got.status != http.StatusOK || *inputCalls != 2 {
		t.Fatalf("input after a move with no click before it: got status %d code %d", got.status, got.Error.Code)
	}

	recordHumanMouseReport(1)
	at.now = at.now.Add(apiHumanInputHold - time.Second)
	recordHumanMouseReport(0)
	at.now = at.now.Add(apiHumanInputHold - time.Second)
	if got := input(); got.status != http.StatusConflict || got.Error.Code != apiErrHumanInput || *inputCalls != 2 {
		t.Fatalf("input while the person moves the mouse after a click: got status %d code %d, handler ran %d times", got.status, got.Error.Code, *inputCalls)
	}

	at.now = at.now.Add(time.Second)
	recordHumanMouseReport(0)
	if got := input(); got.status != http.StatusOK || *inputCalls != 3 {
		t.Fatalf("input after a move that came after the hold: got status %d code %d", got.status, got.Error.Code)
	}
}

func TestRefusedTokenInputDoesNotEndTheHold(t *testing.T) {
	at := setupAPIAccessTest(t)
	inputCalls := at.stub("testInput", RPCHandler{Role: APIRoleControl, Input: true})
	secret := at.token("control", 0)
	input := func() apiTestResponse { return at.call("Bearer "+secret, "testInput") }

	if got := input(); got.status != http.StatusOK {
		t.Fatalf("first input: got status %d", got.status)
	}
	recordHumanMouseReport(1)
	at.now = at.now.Add(time.Second)
	if got := input(); got.Error.Code != apiErrHumanInput {
		t.Fatalf("input after a click: got status %d code %d", got.status, got.Error.Code)
	}

	at.now = at.now.Add(3 * time.Second)
	recordHumanMouseReport(0)
	at.now = at.now.Add(apiHumanInputHold - time.Second)
	if got := input(); got.Error.Code != apiErrHumanInput || *inputCalls != 1 {
		t.Fatalf("input while the person still moves the mouse: got status %d code %d, handler ran %d times", got.status, got.Error.Code, *inputCalls)
	}
}

func TestOnlyAMouseReportWithoutButtonsIsAMove(t *testing.T) {
	for _, tt := range []struct {
		method string
		params map[string]any
		move   bool
	}{
		{"absMouseReport", map[string]any{"x": 1.0, "y": 2.0, "buttons": 0.0}, true},
		{"relMouseReport", map[string]any{"dx": 1.0, "dy": 2.0, "buttons": 0.0}, true},
		{"absMouseReport", map[string]any{"x": 1.0, "y": 2.0, "buttons": 1.0}, false},
		{"wheelReport", map[string]any{"wheelY": 1.0, "wheelX": 0.0}, false},
		{"keypressReport", map[string]any{"key": 4.0, "press": true}, false},
	} {
		if got := rpcIsMouseMove(tt.method, tt.params); got != tt.move {
			t.Errorf("%s %v: move is %v", tt.method, tt.params, got)
		}
	}
}

func TestAPILastUseIsSavedAtMostHourly(t *testing.T) {
	at := setupAPIAccessTest(t)
	secret := at.token("view", 0)
	saves := 0
	previousSave := apiSaveConfig
	apiSaveConfig = func() error {
		saves++
		return nil
	}
	t.Cleanup(func() { apiSaveConfig = previousSave })

	for range 3 {
		at.call("Bearer "+secret, "getDeviceID")
		at.now = at.now.Add(10 * time.Minute)
	}
	if saves != 1 {
		t.Fatalf("three calls in 30 minutes saved the config %d times", saves)
	}
	if used := rpcGetAPIAccess().Tokens[0].LastUsedAt; used == nil || !used.Equal(at.now.Add(-10*time.Minute)) {
		t.Fatalf("the web UI got last use %v", used)
	}
	at.now = at.now.Add(time.Hour)
	at.call("Bearer "+secret, "getDeviceID")
	if saves != 2 {
		t.Fatalf("a call after one more hour saved the config %d times in total", saves)
	}
}

// A View token can read the state of the USB connection to the computer.
func TestUSBStateNeedsOnlyView(t *testing.T) {
	handler, ok := rpcHandlers["getUSBState"]
	if !ok {
		t.Fatal("getUSBState is not in the handler table")
	}
	if handler.role() != APIRoleView {
		t.Fatalf("getUSBState needs the %s role, want view", handler.role())
	}
}
