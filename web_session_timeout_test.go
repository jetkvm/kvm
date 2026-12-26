package kvm

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/pion/webrtc/v4"

	"github.com/jetkvm/kvm/internal/hidrpc"
	"github.com/jetkvm/kvm/internal/network/types"
)

type sessionTimeoutTest struct {
	t      *testing.T
	router *gin.Engine
	now    time.Time
	token  string
}

func setupSessionTimeoutTest(t *testing.T, authMode string, idleMinutes int) *sessionTimeoutTest {
	t.Helper()
	setupMetricsAuthTest(t, authMode)

	previousPath := configPath
	previousClock := localAuthClock
	previousEpoch := localAuthEpoch
	previousSession := currentSession
	configPath = filepath.Join(t.TempDir(), "kvm_config.json")
	t.Cleanup(func() {
		configPath = previousPath
		localAuthClock = previousClock
		localAuthEpoch = previousEpoch
		currentSession = previousSession
		localAuthLastActivity.Store(0)
		expiredLocalAuthToken = ""
	})

	st := &sessionTimeoutTest{t: t, router: setupRouter(), now: time.Unix(1_800_000_000, 0)}
	localAuthClock = func() time.Time { return st.now }
	localAuthEpoch = st.now
	localAuthLastActivity.Store(0)
	expiredLocalAuthToken = ""
	currentSession = nil

	config.LocalAuthIdleMinutes = idleMinutes
	config.NetworkConfig = &types.NetworkConfig{}
	if authMode == "password" {
		st.token = "login-token"
		setLocalAuthToken(st.token)
	}
	return st
}

func (st *sessionTimeoutTest) advance(d time.Duration) {
	st.now = st.now.Add(d)
}

func (st *sessionTimeoutTest) request(path, cookie string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: "authToken", Value: cookie})
	}
	rec := httptest.NewRecorder()
	st.router.ServeHTTP(rec, req)
	return rec
}

func (st *sessionTimeoutTest) expectDevice(want int, what string) *httptest.ResponseRecorder {
	st.t.Helper()
	rec := st.request("/device", st.token)
	expectStatus(st.t, rec, want, what)
	return rec
}

func expectSessionExpired(t *testing.T, rec *httptest.ResponseRecorder, what string) {
	t.Helper()
	expectStatus(t, rec, http.StatusUnauthorized, what)
	var body struct{ Code string }
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Code != sessionExpiredCode {
		t.Fatalf("%s: body %q does not report an expired session", what, rec.Body.String())
	}
}

func savedLocalAuthToken(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	var saved Config
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	return saved.LocalAuthToken
}

func (st *sessionTimeoutTest) openLocalSession() *Session {
	st.t.Helper()
	pc, err := webrtc.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		st.t.Fatal(err)
	}
	rpc, err := pc.CreateDataChannel("rpc", nil)
	if err != nil {
		st.t.Fatal(err)
	}
	session := &Session{
		peerConnection: pc,
		RPCChannel:     rpc,
		done:           make(chan struct{}),
		local:          true,
	}
	st.t.Cleanup(func() { _ = pc.Close() })
	currentSession = session
	return session
}

func waitForPeerClosed(t *testing.T, s *Session) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if s.peerConnection.ConnectionState() == webrtc.PeerConnectionStateClosed {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the WebRTC session of the expired login is still open")
}

func sendHid(s *Session, t hidrpc.MessageType) {
	handler := getOnHidMessageHandler(s, webrtcLogger, "hidrpc")
	handler(webrtc.DataChannelMessage{Data: []byte{byte(t), 0, 0, 0, 0, 0, 0, 0, 0}})
}

func sendRPC(s *Session, method, params string) {
	body := `{"jsonrpc":"2.0","id":1,"method":"` + method + `","params":` + params + `}`
	onRPCMessage(webrtc.DataChannelMessage{IsString: true, Data: []byte(body)}, s)
}

func TestSessionTimeoutExpiresIdleLogin(t *testing.T) {
	st := setupSessionTimeoutTest(t, "password", 15)

	st.advance(14 * time.Minute)
	st.expectDevice(http.StatusOK, "request before the timeout")

	st.advance(15 * time.Minute)
	rec := st.expectDevice(http.StatusUnauthorized, "request after the timeout")
	expectSessionExpired(t, rec, "request after the timeout")
	if got := savedLocalAuthToken(t); got != "" {
		t.Fatalf("saved config still holds the expired token %q", got)
	}

	rec = st.expectDevice(http.StatusUnauthorized, "second request with the expired cookie")
	expectSessionExpired(t, rec, "second request with the expired cookie")
	expectStatus(t, st.request("/metrics", st.token), http.StatusUnauthorized, "metrics with the expired cookie")

	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	req.SetBasicAuth("prometheus", metricsTestPassword)
	rec = httptest.NewRecorder()
	st.router.ServeHTTP(rec, req)
	expectStatus(t, rec, http.StatusOK, "metrics with basic auth after the login expired")
}

func TestSessionTimeoutRequestsExtendLogin(t *testing.T) {
	st := setupSessionTimeoutTest(t, "password", 15)

	for i := 0; i < 6; i++ {
		st.advance(10 * time.Minute)
		st.expectDevice(http.StatusOK, "request every 10 minutes")
	}
	st.advance(15 * time.Minute)
	st.expectDevice(http.StatusUnauthorized, "request 15 minutes after the last one")
}

func TestSessionTimeoutClosesIdleWebRTCSession(t *testing.T) {
	st := setupSessionTimeoutTest(t, "password", 15)
	session := st.openLocalSession()

	for i := 0; i < 3; i++ {
		st.advance(5 * time.Minute)
		sendHid(session, hidrpc.TypeKeypressKeepAliveReport)
		sendRPC(session, "getLocalAuthSessionTimeout", "{}")
		sendRPC(session, "getDeviceID", "{}")
		sendRPC(session, "setVideoSchedule", `{"periodUs":16667,"shiftUs":0}`)
	}

	if !expireIdleLocalAuth() {
		t.Fatal("the sweeper did not expire a login with an open but idle WebRTC session")
	}
	waitForPeerClosed(t, session)
	expectSessionExpired(t, st.request("/device", st.token), "request after the sweeper expired the login")
}

func TestSessionTimeoutInputKeepsLoginAlive(t *testing.T) {
	inputs := map[string]func(*Session){
		"keyboard": func(s *Session) { sendHid(s, hidrpc.TypeKeypressReport) },
		"pointer":  func(s *Session) { sendHid(s, hidrpc.TypePointerReport) },
		"rpc call": func(s *Session) { sendRPC(s, "emitTestLog", `{"level":"DEBUG"}`) },
	}
	for name, input := range inputs {
		t.Run(name, func(t *testing.T) {
			st := setupSessionTimeoutTest(t, "password", 15)
			session := st.openLocalSession()

			for i := 0; i < 6; i++ {
				st.advance(10 * time.Minute)
				input(session)
				if expireIdleLocalAuth() {
					t.Fatal("login expired 10 minutes after the last input")
				}
			}
			st.expectDevice(http.StatusOK, "request after an hour of regular input")
			if session.peerConnection.ConnectionState() == webrtc.PeerConnectionStateClosed {
				t.Fatal("the WebRTC session was closed although the user was active")
			}
		})
	}
}

func TestSessionTimeoutInputOfCloudSessionDoesNotKeepLocalLogin(t *testing.T) {
	st := setupSessionTimeoutTest(t, "password", 15)
	session := st.openLocalSession()
	session.local = false

	st.advance(10 * time.Minute)
	sendHid(session, hidrpc.TypeKeypressReport)
	st.advance(10 * time.Minute)

	if !expireIdleLocalAuth() {
		t.Fatal("cloud session input kept the local login alive")
	}
	time.Sleep(100 * time.Millisecond)
	if session.peerConnection.ConnectionState() == webrtc.PeerConnectionStateClosed {
		t.Fatal("the local login expiry closed a cloud session")
	}
}

func (st *sessionTimeoutTest) send(method, path, cookie, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: "authToken", Value: cookie})
	}
	rec := httptest.NewRecorder()
	st.router.ServeHTTP(rec, req)
	return rec
}

func TestSessionTimeoutClosesSessionAfterPasswordChange(t *testing.T) {
	st := setupSessionTimeoutTest(t, "password", 15)
	session := st.openLocalSession()

	body := `{"oldPassword":"` + metricsTestPassword + `","newPassword":"another password"}`
	expectStatus(t, st.send(http.MethodPut, "/auth/password-local", st.token, body), http.StatusOK, "password change")
	st.token = config.LocalAuthToken

	st.advance(16 * time.Minute)
	if !expireIdleLocalAuth() {
		t.Fatal("the sweeper did not expire the login after the password change")
	}
	waitForPeerClosed(t, session)
}

func TestSessionTimeoutClosesSessionStartedBeforePasswordWasSet(t *testing.T) {
	st := setupSessionTimeoutTest(t, "noPassword", 15)
	config.HashedPassword = ""
	session := st.openLocalSession()

	rec := st.send(http.MethodPost, "/auth/password-local", "", `{"password":"`+metricsTestPassword+`"}`)
	expectStatus(t, rec, http.StatusCreated, "password set during an open session")

	st.advance(10 * time.Minute)
	sendHid(session, hidrpc.TypeKeypressReport)
	st.advance(10 * time.Minute)
	if expireIdleLocalAuth() {
		t.Fatal("input of the open session did not count after the password was set")
	}

	st.advance(6 * time.Minute)
	if !expireIdleLocalAuth() {
		t.Fatal("the sweeper did not expire the login set during the open session")
	}
	waitForPeerClosed(t, session)
}

func TestSessionTimeoutRestartInvalidatesCookie(t *testing.T) {
	st := setupSessionTimeoutTest(t, "password", 15)
	localAuthLastActivity.Store(0)

	expectSessionExpired(t, st.request("/device", st.token), "first request after a restart")
}

func TestSessionTimeoutOffKeepsCookieAcrossRestart(t *testing.T) {
	st := setupSessionTimeoutTest(t, "password", 0)
	localAuthLastActivity.Store(0)

	st.advance(365 * 24 * time.Hour)
	if expireIdleLocalAuth() {
		t.Fatal("the sweeper expired a login with the timeout off")
	}
	st.expectDevice(http.StatusOK, "request a year later with the timeout off")
}

func TestSessionTimeoutDoesNotApplyInNoPasswordMode(t *testing.T) {
	st := setupSessionTimeoutTest(t, "noPassword", 15)

	st.advance(24 * time.Hour)
	if expireIdleLocalAuth() {
		t.Fatal("the sweeper expired a login in noPassword mode")
	}
	expectStatus(t, st.request("/device", ""), http.StatusOK, "request in noPassword mode")
}

func TestSessionTimeoutChangeCountsFromTheChange(t *testing.T) {
	st := setupSessionTimeoutTest(t, "password", 0)
	session := st.openLocalSession()

	st.advance(2 * time.Hour)
	sendRPC(session, "setLocalAuthSessionTimeout", `{"timeoutMinutes":15}`)
	if config.LocalAuthIdleMinutes != 15 {
		t.Fatalf("timeout is %d minutes, want 15", config.LocalAuthIdleMinutes)
	}
	st.expectDevice(http.StatusOK, "request right after the timeout was turned on")

	st.advance(16 * time.Minute)
	st.expectDevice(http.StatusUnauthorized, "request 16 minutes after the last activity")
}

func TestSessionTimeoutRejectsOutOfRangeValues(t *testing.T) {
	setupSessionTimeoutTest(t, "password", 15)

	for _, minutes := range []int{-1, localAuthMaxIdleMinutes + 1} {
		if err := rpcSetLocalAuthSessionTimeout(minutes); err == nil {
			t.Fatalf("timeout of %d minutes was accepted", minutes)
		}
	}
	if config.LocalAuthIdleMinutes != 15 {
		t.Fatalf("rejected values changed the timeout to %d minutes", config.LocalAuthIdleMinutes)
	}
}

func (st *sessionTimeoutTest) signalingServer() *httptest.Server {
	var handlers sync.WaitGroup
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handlers.Add(1)
		defer handlers.Done()
		st.router.ServeHTTP(w, r)
	}))
	st.t.Cleanup(func() {
		handlers.Wait()
		server.Close()
	})
	return server
}

func (st *sessionTimeoutTest) openSignaling(server *httptest.Server) *websocket.Conn {
	st.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	header := http.Header{}
	header.Set("Cookie", "authToken="+st.token)
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+localSignalingPath,
		&websocket.DialOptions{HTTPHeader: header})
	if err != nil {
		st.t.Fatal(err)
	}
	st.t.Cleanup(func() { _ = conn.CloseNow() })
	if _, _, err := conn.Read(ctx); err != nil {
		st.t.Fatalf("reading device metadata: %v", err)
	}
	return conn
}

func offerThenPing(t *testing.T, conn *websocket.Conn) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := conn.Write(ctx, websocket.MessageText, []byte(`{"type":"offer","data":{"sd":""}}`)); err != nil {
		return err
	}
	if err := conn.Write(ctx, websocket.MessageText, []byte("ping")); err != nil {
		return err
	}
	for {
		_, msg, err := conn.Read(ctx)
		if err != nil {
			return err
		}
		if string(msg) == "pong" {
			return nil
		}
	}
}

func TestSessionTimeoutSignalingSocketIsBoundToItsLogin(t *testing.T) {
	rotations := map[string]func(st *sessionTimeoutTest) *httptest.ResponseRecorder{
		"password change": func(st *sessionTimeoutTest) *httptest.ResponseRecorder {
			body := `{"oldPassword":"` + metricsTestPassword + `","newPassword":"another password"}`
			return st.send(http.MethodPut, "/auth/password-local", st.token, body)
		},
		"new login": func(st *sessionTimeoutTest) *httptest.ResponseRecorder {
			return st.send(http.MethodPost, "/auth/login-local", "", `{"password":"`+metricsTestPassword+`"}`)
		},
	}
	for name, rotate := range rotations {
		t.Run(name, func(t *testing.T) {
			st := setupSessionTimeoutTest(t, "password", 15)
			server := st.signalingServer()

			if err := offerThenPing(t, st.openSignaling(server)); err != nil {
				t.Fatalf("offer on a socket of the current login: %v", err)
			}

			stale := st.openSignaling(server)
			expectStatus(t, rotate(st), http.StatusOK, name)
			st.token = config.LocalAuthToken

			err := offerThenPing(t, stale)
			if status := websocket.CloseStatus(err); status != signalingStatusSessionExpired {
				t.Fatalf("offer on a socket of the replaced login: got %v, want close status %d", err, signalingStatusSessionExpired)
			}
			if err := offerThenPing(t, st.openSignaling(server)); err != nil {
				t.Fatalf("offer on a socket of the new login: %v", err)
			}
		})
	}
}

type browser struct {
	t      *testing.T
	server *httptest.Server
	client *http.Client
}

type authAnswer struct {
	status int
	code   string
}

func (st *sessionTimeoutTest) browser(server *httptest.Server) *browser {
	st.t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		st.t.Fatal(err)
	}
	serverURL, err := url.Parse(server.URL)
	if err != nil {
		st.t.Fatal(err)
	}
	jar.SetCookies(serverURL, []*http.Cookie{{Name: "authToken", Value: st.token, Path: "/"}})
	return &browser{t: st.t, server: server, client: &http.Client{Jar: jar}}
}

func readAuthAnswer(t *testing.T, resp *http.Response) authAnswer {
	t.Helper()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	var parsed struct{ Code string }
	_ = json.Unmarshal(body, &parsed)
	return authAnswer{status: resp.StatusCode, code: parsed.Code}
}

func (b *browser) send(method, path, body string) authAnswer {
	b.t.Helper()
	req, err := http.NewRequest(method, b.server.URL+path, strings.NewReader(body))
	if err != nil {
		b.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := b.client.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer resp.Body.Close()
	return readAuthAnswer(b.t, resp)
}

func (b *browser) get(path string) authAnswer {
	b.t.Helper()
	return b.send(http.MethodGet, path, "")
}

func (b *browser) signaling() authAnswer {
	b.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(b.server.URL, "http")+localSignalingPath,
		&websocket.DialOptions{HTTPClient: b.client})
	if err != nil {
		if resp == nil {
			b.t.Fatal(err)
		}
		return readAuthAnswer(b.t, resp)
	}
	defer func() { _ = conn.CloseNow() }()
	if _, _, err := conn.Read(ctx); err != nil {
		b.t.Fatalf("reading device metadata: %v", err)
	}
	return authAnswer{status: resp.StatusCode}
}

func TestSessionTimeoutReasonSurvivesTheFirstRequest(t *testing.T) {
	endings := map[string]func(st *sessionTimeoutTest){
		"restart":      func(st *sessionTimeoutTest) { localAuthLastActivity.Store(0) },
		"idle timeout": func(st *sessionTimeoutTest) { st.advance(16 * time.Minute) },
	}
	requests := map[string]func(b *browser) authAnswer{
		"signaling reconnect": func(b *browser) authAnswer { return b.signaling() },
		"page load":           func(b *browser) authAnswer { return b.get("/device") },
		"stats poll":          func(b *browser) authAnswer { return b.get("/webrtc/stats") },
		"metrics":             func(b *browser) authAnswer { return b.get("/metrics") },
	}
	orders := map[string][]string{
		"signaling reconnect":                 {"signaling reconnect"},
		"page load":                           {"page load"},
		"stats poll":                          {"stats poll"},
		"metrics":                             {"metrics"},
		"two tabs, signaling reconnect first": {"signaling reconnect", "page load"},
		"two tabs, page load first":           {"page load", "signaling reconnect"},
		"two tabs, both signaling reconnects": {"signaling reconnect", "signaling reconnect"},
	}
	for endingName, end := range endings {
		for orderName, order := range orders {
			t.Run(endingName+"/"+orderName, func(t *testing.T) {
				st := setupSessionTimeoutTest(t, "password", 15)
				server := st.signalingServer()
				b := st.browser(server)
				end(st)

				for _, name := range order {
					if got := requests[name](b); got.status != http.StatusUnauthorized {
						t.Fatalf("%s with the ended login: got status %d, want %d", name, got.status, http.StatusUnauthorized)
					}
				}
				if got := b.get("/device"); got.status != http.StatusUnauthorized || got.code != sessionExpiredCode {
					t.Fatalf("login page check after %v: got status %d code %q, want status %d code %q",
						order, got.status, got.code, http.StatusUnauthorized, sessionExpiredCode)
				}

				st.advance(time.Hour)
				if got := b.signaling(); got.status != http.StatusUnauthorized {
					t.Fatalf("signaling with the ended login an hour later: got status %d, want %d", got.status, http.StatusUnauthorized)
				}
				if got := b.get("/device"); got.code != sessionExpiredCode {
					t.Fatalf("page load with the ended login an hour later: got status %d code %q, want code %q", got.status, got.code, sessionExpiredCode)
				}

				login := b.send(http.MethodPost, "/auth/login-local", `{"password":"`+metricsTestPassword+`"}`)
				if login.status != http.StatusOK {
					t.Fatalf("new login: got status %d, want %d", login.status, http.StatusOK)
				}
				if got := b.get("/device"); got.status != http.StatusOK {
					t.Fatalf("page load after the new login: got status %d, want %d", got.status, http.StatusOK)
				}
				if got := b.signaling(); got.status != http.StatusSwitchingProtocols {
					t.Fatalf("signaling after the new login: got status %d, want %d", got.status, http.StatusSwitchingProtocols)
				}
			})
		}
	}
}
