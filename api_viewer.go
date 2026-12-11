package kvm

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

// An API token can open the local signaling connection as a viewer: the
// session gets the video and the audio, and nothing else. The JetKVM closes
// incoming data channels and media tracks, so a viewer sends no input and
// calls no methods. By default a viewer does not take over a session: while
// one is open, its offer is refused. A session that starts later takes over
// from it as from any session. A viewer that asks with takeover=1 (Admin
// role) takes over the open session, as a browser that opens the page does.
// A session ends within a second once its token stops working.

const signalingViewerKey = "signalingViewer"

var errSessionInUse = errors.New("another session is open on this JetKVM; a token session can only watch while no other session is open, so try again later")

// apiViewer is the token that a signaling connection came in with.
type apiViewer struct {
	token    *APIToken
	takeover bool // takes over an open session, as a new browser session does
}

// stillValid says whether the token can still be used: it is not revoked or
// expired, and API access is on.
func (v *apiViewer) stillValid() bool {
	return apiAccessError(v.token) == nil
}

// watch ends the viewer's session once its token stops working, as the
// terminal and serial streams of a token end.
func (v *apiViewer) watch(session *Session) {
	ticker := time.NewTicker(apiStreamWatch)
	defer ticker.Stop()
	for {
		select {
		case <-session.done:
			return
		case <-ticker.C:
		}
		if apiErr := apiAccessError(v.token); apiErr != nil {
			apiLogger.Info().Str("token", v.token.Name).Msg("ending a token session: " + apiErr.Message)
			if session.signaling != nil {
				_ = session.signaling.Close(signalingStatusSessionExpired, "token not valid")
			}
			_ = session.peerConnection.Close()
			return
		}
	}
}

// signalingAuthMiddleware lets a signaling connection in with the login
// cookie, as protectedMiddleware does, or with an API token as a viewer.
func signalingAuthMiddleware() gin.HandlerFunc {
	cookie := protectedMiddleware()
	return func(c *gin.Context) {
		authorization := c.GetHeader("Authorization")
		scheme, _, _ := strings.Cut(authorization, " ")
		if !strings.EqualFold(scheme, "Bearer") {
			cookie(c)
			return
		}
		token, apiErr := authenticateAPIToken(authorization)
		if apiErr != nil {
			writeAPIError(c, nil, apiErr)
			return
		}
		takeover := c.Query("takeover") == "1"
		// Taking over ends a person's session and their control, which only
		// an Admin token may do.
		if takeover && !token.Role.allows(APIRoleAdmin) {
			writeAPIError(c, nil, &apiError{Status: http.StatusForbidden, Code: apiErrForbidden, Message: "Taking over a session needs the Admin role."})
			return
		}
		c.Set(signalingViewerKey, &apiViewer{token: token, takeover: takeover})
		c.Next()
	}
}

// viewerMayStart refuses a viewer's offer while another session is open,
// unless the viewer asked to take over.
func viewerMayStart(viewer *apiViewer) error {
	if viewer != nil && !viewer.takeover && activeSession() != nil {
		return errSessionInUse
	}
	return nil
}

// takeOverIfIdle makes a viewer's session the current one only if no session
// is open, so a viewer never ends a person's session.
func takeOverIfIdle(next *Session) bool {
	sessionSwitchMu.Lock()
	defer sessionSwitchMu.Unlock()
	if currentSession != nil {
		return false
	}
	currentSession = next
	return true
}
