package kvm

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

type webRequest struct {
	method      string
	target      string
	host        string
	origin      string
	accept      string
	contentType string
	body        string
	cookie      *http.Cookie
}

func (st *sessionTimeoutTest) serve(wr webRequest) *httptest.ResponseRecorder {
	req := httptest.NewRequest(wr.method, wr.target, strings.NewReader(wr.body))
	if wr.host != "" {
		req.Host = wr.host
	}
	if wr.origin != "" {
		req.Header.Set("Origin", wr.origin)
	}
	if wr.accept != "" {
		req.Header.Set("Accept", wr.accept)
	}
	if wr.contentType != "" {
		req.Header.Set("Content-Type", wr.contentType)
	}
	if wr.cookie != nil {
		req.AddCookie(wr.cookie)
	}
	rec := httptest.NewRecorder()
	st.router.ServeHTTP(rec, req)
	return rec
}

func passwordLoginRequest(origin, contentType string) webRequest {
	return webRequest{
		method:      http.MethodPost,
		target:      "/auth/login-local",
		host:        "kvm.local",
		origin:      origin,
		contentType: contentType,
		body:        `{"password":"` + metricsTestPassword + `"}`,
	}
}

func TestOriginCheckOfStateChangingRequests(t *testing.T) {
	cases := []struct {
		name   string
		host   string
		origin string
		want   int
	}{
		{"no Origin", "kvm.local", "", http.StatusOK},
		{"same origin", "kvm.local", "http://kvm.local", http.StatusOK},
		{"same origin over HTTPS", "kvm.local", "https://kvm.local", http.StatusOK},
		{"same origin on another port", "192.168.1.10:8080", "http://192.168.1.10:8080", http.StatusOK},
		{"host in other case", "KVM.local", "http://kvm.LOCAL", http.StatusOK},
		{"other site", "kvm.local", "http://evil.example", http.StatusForbidden},
		{"other site with the device name as prefix", "kvm.local", "http://kvm.local.evil.example", http.StatusForbidden},
		{"other port", "kvm.local", "http://kvm.local:8080", http.StatusForbidden},
		{"default port against a non-default port", "kvm.local:8080", "http://kvm.local", http.StatusForbidden},
		{"opaque origin", "kvm.local", "null", http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := setupSessionTimeoutTest(t, "password", 0)
			wr := passwordLoginRequest(tc.origin, "application/json")
			wr.host = tc.host
			rec := st.serve(wr)
			expectStatus(t, rec, tc.want, "login")
			if tc.want == http.StatusForbidden && config.LocalAuthToken != st.token {
				t.Fatal("a refused login replaced the login token")
			}
		})
	}
}

func TestOriginCheckCoversEveryWriteMethod(t *testing.T) {
	st := setupSessionTimeoutTest(t, "noPassword", 0)
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		wr := webRequest{method: method, target: "/auth/local-password", origin: "http://evil.example"}
		expectStatus(t, st.serve(wr), http.StatusForbidden, method+" from another origin")
		wr.origin = ""
		if rec := st.serve(wr); rec.Code == http.StatusForbidden {
			t.Fatalf("%s without Origin: got status %d", method, rec.Code)
		}
	}
}

func TestOriginCheckLetsReadsThrough(t *testing.T) {
	st := setupSessionTimeoutTest(t, "noPassword", 0)
	rec := st.serve(webRequest{method: http.MethodGet, target: "/device", origin: "http://evil.example"})
	expectStatus(t, rec, http.StatusOK, "GET from another origin")
}

func TestOriginCheckInNoPasswordMode(t *testing.T) {
	st := setupSessionTimeoutTest(t, "noPassword", 0)
	config.HashedPassword = ""
	setPassword := webRequest{
		method:      http.MethodPost,
		target:      "/auth/password-local",
		host:        "kvm.local",
		origin:      "http://evil.example",
		contentType: "application/json",
		body:        `{"password":"a new password"}`,
	}

	expectStatus(t, st.serve(setPassword), http.StatusForbidden, "password from another origin")
	if config.HashedPassword != "" || config.LocalAuthMode != "noPassword" {
		t.Fatal("a request from another origin set a password")
	}

	setPassword.origin = "http://kvm.local"
	expectStatus(t, st.serve(setPassword), http.StatusCreated, "password from the device UI")
}

func TestOriginCheckDuringSetup(t *testing.T) {
	st := setupSessionTimeoutTest(t, "", 0)
	config.HashedPassword = ""
	setup := webRequest{
		method:      http.MethodPost,
		target:      "/device/setup",
		host:        "kvm.local",
		origin:      "http://evil.example",
		contentType: "application/json",
		body:        `{"localAuthMode":"noPassword"}`,
	}

	expectStatus(t, st.serve(setup), http.StatusForbidden, "setup from another origin")
	if config.LocalAuthMode != "" {
		t.Fatal("a request from another origin set the device up")
	}

	setup.origin = "http://kvm.local"
	expectStatus(t, st.serve(setup), http.StatusOK, "setup from the device UI")
}

func TestJSONRoutesRefuseOtherContentTypes(t *testing.T) {
	cases := []struct {
		contentType string
		want        int
	}{
		{"application/json", http.StatusOK},
		{"application/json; charset=utf-8", http.StatusOK},
		{"Application/JSON", http.StatusOK},
		{"text/plain", http.StatusUnsupportedMediaType},
		{"text/plain; charset=utf-8", http.StatusUnsupportedMediaType},
		{"application/x-www-form-urlencoded", http.StatusUnsupportedMediaType},
		{"multipart/form-data; boundary=x", http.StatusUnsupportedMediaType},
		{"", http.StatusUnsupportedMediaType},
	}
	for _, tc := range cases {
		t.Run(tc.contentType, func(t *testing.T) {
			st := setupSessionTimeoutTest(t, "password", 0)
			rec := st.serve(passwordLoginRequest("", tc.contentType))
			expectStatus(t, rec, tc.want, "login")
			if tc.want != http.StatusOK && config.LocalAuthToken != st.token {
				t.Fatal("a refused login replaced the login token")
			}
		})
	}
}

func TestEveryJSONRouteRefusesPlainText(t *testing.T) {
	routes := []struct{ method, target string }{
		{http.MethodPost, "/cloud/register"},
		{http.MethodPost, "/auth/password-local"},
		{http.MethodPut, "/auth/password-local"},
		{http.MethodDelete, "/auth/local-password"},
	}
	for _, route := range routes {
		t.Run(route.method+" "+route.target, func(t *testing.T) {
			st := setupSessionTimeoutTest(t, "noPassword", 0)
			config.HashedPassword = ""
			wr := webRequest{method: route.method, target: route.target, contentType: "text/plain", body: `{"password":"a new password"}`}
			expectStatus(t, st.serve(wr), http.StatusUnsupportedMediaType, "text/plain")
			if config.HashedPassword != "" {
				t.Fatal("a text/plain request set a password")
			}
		})
	}
}

func TestSetupRefusesPlainText(t *testing.T) {
	st := setupSessionTimeoutTest(t, "", 0)
	config.HashedPassword = ""
	rec := st.serve(webRequest{
		method:      http.MethodPost,
		target:      "/device/setup",
		contentType: "text/plain",
		body:        `{"localAuthMode":"noPassword"}`,
	})
	expectStatus(t, rec, http.StatusUnsupportedMediaType, "setup as text/plain")
	if config.LocalAuthMode != "" {
		t.Fatal("a text/plain request set the device up")
	}
}

func onlyCookie(t *testing.T, rec *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("got %d cookies, want 1", len(cookies))
	}
	return cookies[0]
}

func TestLoginCookieAttributes(t *testing.T) {
	cases := []struct {
		name       string
		target     string
		cookieName string
		secure     bool
	}{
		{"HTTP", "http://kvm.local/auth/login-local", "authToken", false},
		{"HTTPS", "https://kvm.local/auth/login-local", "__Secure-authToken", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := setupSessionTimeoutTest(t, "password", 0)
			login := passwordLoginRequest("", "application/json")
			login.target = tc.target
			rec := st.serve(login)
			expectStatus(t, rec, http.StatusOK, "login")

			cookie := onlyCookie(t, rec)
			if cookie.Name != tc.cookieName || cookie.Value != config.LocalAuthToken {
				t.Fatalf("login cookie is %s=%q, want %s with the new token", cookie.Name, cookie.Value, tc.cookieName)
			}
			if cookie.SameSite != http.SameSiteStrictMode || !cookie.HttpOnly || cookie.Secure != tc.secure || cookie.Path != "/" {
				t.Fatalf("login cookie attributes: %q", rec.Header().Get("Set-Cookie"))
			}

			logout := st.serve(webRequest{
				method: http.MethodPost,
				target: strings.Replace(tc.target, "login-local", "logout", 1),
				cookie: &http.Cookie{Name: cookie.Name, Value: cookie.Value},
			})
			expectStatus(t, logout, http.StatusOK, "logout")
			cleared := onlyCookie(t, logout)
			if cleared.Name != cookie.Name || cleared.Value != "" || cleared.MaxAge >= 0 {
				t.Fatalf("logout cookie: %q", logout.Header().Get("Set-Cookie"))
			}
			if cleared.SameSite != cookie.SameSite || cleared.HttpOnly != cookie.HttpOnly ||
				cleared.Secure != cookie.Secure || cleared.Path != cookie.Path {
				t.Fatalf("logout cookie %q does not match login cookie %q",
					logout.Header().Get("Set-Cookie"), rec.Header().Get("Set-Cookie"))
			}
		})
	}
}

func TestLoginCookieIsReadOnlyOnItsScheme(t *testing.T) {
	cases := []struct {
		target     string
		cookieName string
		want       int
	}{
		{"http://kvm.local/device", "authToken", http.StatusOK},
		{"https://kvm.local/device", "__Secure-authToken", http.StatusOK},
		{"http://kvm.local/device", "__Secure-authToken", http.StatusUnauthorized},
		{"https://kvm.local/device", "authToken", http.StatusUnauthorized},
	}
	for _, tc := range cases {
		t.Run(tc.cookieName+" on "+tc.target, func(t *testing.T) {
			st := setupSessionTimeoutTest(t, "password", 0)
			rec := st.serve(webRequest{
				method: http.MethodGet,
				target: tc.target,
				cookie: &http.Cookie{Name: tc.cookieName, Value: st.token},
			})
			expectStatus(t, rec, tc.want, "page load")
		})
	}
}

func dialWithOrigin(t *testing.T, url, origin string) (*websocket.Conn, int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	header := http.Header{}
	header.Set("Origin", origin)
	conn, resp, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPHeader: header})
	if resp == nil {
		t.Fatalf("no handshake answer: %v", err)
	}
	if err == nil {
		t.Cleanup(func() { _ = conn.CloseNow() })
	}
	return conn, resp.StatusCode
}

func TestWebSocketsRefuseOtherOrigins(t *testing.T) {
	st := setupSessionTimeoutTest(t, "noPassword", 0)
	server := st.signalingServer()
	for _, path := range []string{localSignalingPath, cameraSocketPath} {
		url := "ws" + strings.TrimPrefix(server.URL, "http") + path
		if _, status := dialWithOrigin(t, url, "http://evil.example"); status != http.StatusForbidden {
			t.Fatalf("%s from another origin: got status %d, want %d", path, status, http.StatusForbidden)
		}
		if _, status := dialWithOrigin(t, url, "null"); status != http.StatusForbidden {
			t.Fatalf("%s from an opaque origin: got status %d, want %d", path, status, http.StatusForbidden)
		}
		conn, status := dialWithOrigin(t, url, server.URL)
		if status != http.StatusSwitchingProtocols {
			t.Fatalf("%s from the device UI: got status %d, want %d", path, status, http.StatusSwitchingProtocols)
		}
		_ = conn.CloseNow()
	}
}
