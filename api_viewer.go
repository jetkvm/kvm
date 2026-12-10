package kvm

import (
	"errors"
	"strings"

	"github.com/gin-gonic/gin"
)

// An API token can open the local signaling connection as a viewer: the
// session gets the video and the audio, and nothing else. The JetKVM closes
// each data channel that the client opens, so a viewer sends no input and
// calls no methods. A viewer never takes over a session: while one is open,
// its offer is refused, and a session that starts later takes over from it as
// from any session.

const signalingViewerKey = "signalingViewer"

var errSessionInUse = errors.New("another session is open on this JetKVM; a token session can only watch while no other session is open, so try again later")

// apiViewer is the token that a signaling connection came in with.
type apiViewer struct {
	name          string
	authorization string
}

// stillValid says whether the token can still be used: it is not revoked or
// expired, and API access is on.
func (v *apiViewer) stillValid() bool {
	_, apiErr := authenticateAPIToken(v.authorization)
	return apiErr == nil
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
		c.Set(signalingViewerKey, &apiViewer{name: token.Name, authorization: authorization})
		c.Next()
	}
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
	cancelKeyboardMacro()
	return true
}
