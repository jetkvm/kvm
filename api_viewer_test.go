package kvm

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// The signaling route takes the login cookie, or an API token for a viewer.
func TestSignalingTakesCookieOrToken(t *testing.T) {
	at := setupAPIAccessTest(t)
	config.LocalAuthMode = "password"
	config.LocalAuthToken = "cookie-token"
	view := at.token("view", 0)
	at.router.GET("/signaling-test", signalingAuthMiddleware(), func(c *gin.Context) {
		v, ok := c.Get(signalingViewerKey)
		if !ok {
			c.String(http.StatusOK, "person")
			return
		}
		c.String(http.StatusOK, "viewer "+v.(*apiViewer).name)
	})
	get := func(set func(*http.Request)) (int, string) {
		req := httptest.NewRequest(http.MethodGet, "/signaling-test", nil)
		if set != nil {
			set(req)
		}
		rec := httptest.NewRecorder()
		at.router.ServeHTTP(rec, req)
		return rec.Code, rec.Body.String()
	}

	cases := []struct {
		name string
		set  func(*http.Request)
		code int
		body string
	}{
		{"nothing", nil, http.StatusUnauthorized, ""},
		{"login cookie", func(q *http.Request) { q.AddCookie(&http.Cookie{Name: "authToken", Value: "cookie-token"}) }, http.StatusOK, "person"},
		{"old login cookie", func(q *http.Request) { q.AddCookie(&http.Cookie{Name: "authToken", Value: "replaced"}) }, http.StatusUnauthorized, ""},
		{"API token", func(q *http.Request) { q.Header.Set("Authorization", "Bearer "+view) }, http.StatusOK, "viewer test-view"},
		{"unknown token", func(q *http.Request) { q.Header.Set("Authorization", "Bearer jk_"+strings.Repeat("0", 48)) }, http.StatusUnauthorized, ""},
	}
	for _, tc := range cases {
		code, body := get(tc.set)
		if code != tc.code || !strings.Contains(body, tc.body) {
			t.Errorf("%s: status %d body %q, want %d %q", tc.name, code, body, tc.code, tc.body)
		}
	}

	config.APIAccess.Enabled = false
	if code, _ := get(func(q *http.Request) { q.Header.Set("Authorization", "Bearer "+view) }); code != http.StatusForbidden {
		t.Errorf("API access off: status %d, want 403", code)
	}
	if config.LocalAuthToken != "cookie-token" {
		t.Errorf("the login token changed: %q", config.LocalAuthToken)
	}
}

// A viewer's next session request is refused once its token stops working.
func TestViewerStopsWithItsToken(t *testing.T) {
	at := setupAPIAccessTest(t)
	view := at.token("view", 0)
	viewer := &apiViewer{name: "test-view", authorization: "Bearer " + view}
	if !viewer.stillValid() {
		t.Fatal("a working token is not valid")
	}
	if err := rpcRevokeAPIToken(config.APIAccess.Tokens[0].ID); err != nil {
		t.Fatal(err)
	}
	if viewer.stillValid() {
		t.Fatal("a revoked token is still valid")
	}
}

// A viewer's session becomes the current one only when no session is open;
// it never ends a person's session.
func TestViewerNeverTakesOverASession(t *testing.T) {
	previous := currentSession
	t.Cleanup(func() { currentSession = previous })

	person := &Session{}
	currentSession = person
	if takeOverIfIdle(&Session{viewOnly: true}) || currentSession != person {
		t.Fatal("a viewer took over a person's session")
	}

	currentSession = nil
	viewer := &Session{viewOnly: true}
	if !takeOverIfIdle(viewer) || currentSession != viewer {
		t.Fatal("a viewer could not start with no session open")
	}
}
