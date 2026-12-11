package kvm

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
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
		c.String(http.StatusOK, "viewer "+v.(*apiViewer).token.Name)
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

// Once its token stops working, a viewer's next session request is refused
// and its open session ends.
func TestViewerStopsWithItsToken(t *testing.T) {
	at := setupAPIAccessTest(t)
	token, apiErr := authenticateAPIToken("Bearer " + at.token("view", 0))
	if apiErr != nil {
		t.Fatal(apiErr.Message)
	}
	viewer := &apiViewer{token: token}
	if !viewer.stillValid() {
		t.Fatal("a working token is not valid")
	}
	peer, err := webrtc.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	session := &Session{viewOnly: true, peerConnection: peer, done: make(chan struct{})}
	defer session.close()
	watched := make(chan struct{})
	go func() {
		viewer.watch(session)
		close(watched)
	}()

	if err := rpcRevokeAPIToken(token.ID); err != nil {
		t.Fatal(err)
	}
	if viewer.stillValid() {
		t.Fatal("a revoked token is still valid")
	}
	select {
	case <-watched:
	case <-time.After(5 * apiStreamWatch):
		t.Fatal("the session of a revoked token stayed open")
	}
	if state := peer.ConnectionState(); state != webrtc.PeerConnectionStateClosed {
		t.Fatalf("the session of a revoked token is %s, want closed", state)
	}
}

// A browser login that runs out does not end a viewer: it came in with a
// token.
func TestViewerOutlivesTheLogin(t *testing.T) {
	for _, viewOnly := range []bool{false, true} {
		peer, err := webrtc.NewPeerConnection(webrtc.Configuration{})
		if err != nil {
			t.Fatal(err)
		}
		defer peer.Close()
		session := &Session{local: true, viewOnly: viewOnly, peerConnection: peer}
		session.endForExpiredLogin()
		deadline := time.Now().Add(2 * time.Second)
		for !viewOnly && peer.ConnectionState() != webrtc.PeerConnectionStateClosed {
			if time.Now().After(deadline) {
				t.Fatal("an expired login left the browser session open")
			}
			time.Sleep(10 * time.Millisecond)
		}
		if viewOnly {
			time.Sleep(100 * time.Millisecond)
			if peer.ConnectionState() == webrtc.PeerConnectionStateClosed {
				t.Fatal("an expired login closed a viewer")
			}
		}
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

// takeover=1 needs the Admin role, as it can end a person's control, and lets
// the viewer start while a session is open.
func TestViewerTakeover(t *testing.T) {
	at := setupAPIAccessTest(t)
	view, control, admin := at.token("view", 0), at.token("control", 0), at.token("admin", 0)
	at.router.GET("/signaling-takeover", signalingAuthMiddleware(), func(c *gin.Context) {
		v, _ := c.Get(signalingViewerKey)
		if v.(*apiViewer).takeover {
			c.String(http.StatusOK, "takeover")
			return
		}
		c.String(http.StatusOK, "watch")
	})
	get := func(token, query string) (int, string) {
		req := httptest.NewRequest(http.MethodGet, "/signaling-takeover"+query, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		at.router.ServeHTTP(rec, req)
		return rec.Code, rec.Body.String()
	}
	if code, body := get(view, "?takeover=1"); code != http.StatusForbidden {
		t.Errorf("a View token asking to take over: %d %q, want 403", code, body)
	}
	if code, body := get(control, "?takeover=1"); code != http.StatusForbidden {
		t.Errorf("a Control token asking to take over: %d %q, want 403", code, body)
	}
	if code, body := get(admin, "?takeover=1"); code != http.StatusOK || body != "takeover" {
		t.Errorf("an Admin token asking to take over: %d %q", code, body)
	}
	if code, body := get(view, ""); code != http.StatusOK || body != "watch" {
		t.Errorf("a View token watching: %d %q", code, body)
	}

	previous := currentSession
	t.Cleanup(func() { currentSession = previous })
	currentSession = &Session{}
	if viewerMayStart(&apiViewer{}) == nil {
		t.Error("a viewer may start while a session is open")
	}
	if err := viewerMayStart(&apiViewer{takeover: true}); err != nil {
		t.Errorf("a viewer asking to take over was refused: %v", err)
	}
	if err := viewerMayStart(nil); err != nil {
		t.Errorf("a person's offer was refused: %v", err)
	}
}

// A viewer owns no host input: starting one, closing one, and one taking
// over from another leave a macro and held keys of API calls alone. A viewer
// that takes over from a person ends that person's input, as a browser does.
func TestViewerPreservesAPIInput(t *testing.T) {
	previousSession, previousRun, previousRelease := currentSession, keyboardMacroCurrent, releaseHeldInput
	t.Cleanup(func() {
		currentSession, keyboardMacroCurrent, releaseHeldInput = previousSession, previousRun, previousRelease
	})
	open := func(viewOnly bool) *Session {
		peer, err := webrtc.NewPeerConnection(webrtc.Configuration{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = peer.Close() })
		return &Session{viewOnly: viewOnly, peerConnection: peer}
	}
	for _, tc := range []struct {
		phase string
		act   func(viewer *Session)
		ends  bool // the macro is canceled and held input released
	}{
		{"start", func(viewer *Session) {
			currentSession = nil
			if !takeOverIfIdle(viewer) {
				t.Fatal("viewer could not start while idle")
			}
		}, false},
		{"disconnect", func(viewer *Session) {
			currentSession = viewer
			endSessionInput(viewer)
			if currentSession != nil {
				t.Fatal("closed viewer kept the session slot")
			}
		}, false},
		{"takeover while idle", func(viewer *Session) {
			currentSession = nil
			takeOverCurrentSession(viewer)
		}, false},
		{"takeover from a viewer", func(viewer *Session) {
			currentSession = open(true)
			takeOverCurrentSession(viewer)
		}, false},
		{"takeover from a person", func(viewer *Session) {
			currentSession = open(false)
			takeOverCurrentSession(viewer)
		}, true},
	} {
		t.Run(tc.phase, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			// An API macro has no browser session owner.
			keyboardMacroCurrent = &keyboardMacroRun{ctx: ctx, cancel: cancel}
			released := false
			releaseHeldInput = func() { released = true }
			tc.act(open(true))
			if canceled := ctx.Err() != nil; canceled != tc.ends || released != tc.ends {
				t.Fatalf("macro canceled=%v, input released=%v, want both %v", canceled, released, tc.ends)
			}
		})
	}
}

func TestViewerRejectsMicrophone(t *testing.T) {
	useSessionTestGlobals(t)
	for _, tc := range []struct {
		name     string
		viewOnly bool
	}{
		{"browser microphone", false},
		{"token viewer", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, err := webrtc.NewPeerConnection(webrtc.Configuration{})
			if err != nil {
				t.Fatal(err)
			}
			defer client.GracefulClose()
			track, err := webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{
				MimeType: webrtc.MimeTypePCMU, ClockRate: 8000,
			}, "microphone", "test")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := client.AddTrack(track); err != nil {
				t.Fatal(err)
			}
			offer, err := client.CreateOffer(nil)
			if err != nil {
				t.Fatal(err)
			}
			gathered := webrtc.GatheringCompletePromise(client)
			if err := client.SetLocalDescription(offer); err != nil {
				t.Fatal(err)
			}
			<-gathered
			raw, err := json.Marshal(client.LocalDescription())
			if err != nil {
				t.Fatal(err)
			}
			server, err := newSession(SessionConfig{ViewOnly: tc.viewOnly})
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				_ = server.peerConnection.GracefulClose()
				waitForSessions(t, 0)
				// The microphone is let go after the session count drops;
				// the next case must not find it shared.
				for deadline := time.Now().Add(5 * time.Second); microphone.state().Sharing && time.Now().Before(deadline); {
					time.Sleep(10 * time.Millisecond)
				}
			}()
			gathered = webrtc.GatheringCompletePromise(server.peerConnection)
			if _, err := server.ExchangeOffer(base64.StdEncoding.EncodeToString(raw)); err != nil {
				t.Fatal(err)
			}
			<-gathered
			if err := client.SetRemoteDescription(*server.peerConnection.LocalDescription()); err != nil {
				t.Fatal(err)
			}
			receivers := server.peerConnection.GetReceivers()
			if len(receivers) != 1 {
				t.Fatalf("got %d receivers, want one audio receiver", len(receivers))
			}
			closed := make(chan error, 1)
			if tc.viewOnly {
				go func() {
					_, _, err := receivers[0].Read(make([]byte, 1500))
					closed <- err
				}()
			}
			deadline := time.NewTimer(10 * time.Second)
			defer deadline.Stop()
			ticker := time.NewTicker(20 * time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case err := <-closed:
					if !errors.Is(err, io.ErrClosedPipe) && !errors.Is(err, io.EOF) {
						t.Fatalf("viewer receiver did not close: %v", err)
					}
					if microphone.state().Sharing {
						t.Fatal("viewer acquired the host microphone")
					}
					return
				case <-ticker.C:
					if err := track.WriteSample(media.Sample{Data: make([]byte, 160), Duration: 20 * time.Millisecond}); err != nil {
						t.Fatal(err)
					}
					if !tc.viewOnly && microphone.state().Sharing {
						return
					}
				case <-deadline.C:
					t.Fatal("microphone was neither accepted by the browser session nor rejected by the viewer")
				}
			}
		})
	}
}
