package kvm

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/pprof"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	gin_logger "github.com/gin-contrib/logger"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jetkvm/kvm/internal/diagnostics"
	"github.com/jetkvm/kvm/internal/logging"
	"github.com/jetkvm/kvm/internal/supervisor"
	"github.com/jetkvm/kvm/internal/timinglog"
	"github.com/pion/webrtc/v4"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/rs/zerolog"
	"github.com/vearutop/statigz"
	"golang.org/x/crypto/bcrypt"
)

//nolint:typecheck
//go:embed all:static
var staticFiles embed.FS

type WebRTCSessionRequest struct {
	Sd         string   `json:"sd"`
	OidcGoogle string   `json:"OidcGoogle,omitempty"`
	IP         string   `json:"ip,omitempty"`
	ICEServers []string `json:"iceServers,omitempty"`
}

type SetPasswordRequest struct {
	Password string `json:"password"`
}

type LoginRequest struct {
	Password string `json:"password"`
}

type ChangePasswordRequest struct {
	OldPassword string `json:"oldPassword"`
	NewPassword string `json:"newPassword"`
}

type LocalDevice struct {
	AuthMode     *string `json:"authMode"`
	DeviceID     string  `json:"deviceId"`
	LoopbackOnly bool    `json:"loopbackOnly"`
}

type DeviceStatus struct {
	IsSetup bool   `json:"isSetup"`
	SKU     string `json:"sku"`
}

type SetupRequest struct {
	LocalAuthMode string `json:"localAuthMode"`
	Password      string `json:"password,omitempty"`
}

var cachableFileExtensions = []string{
	".jpg", ".jpeg", ".png", ".svg", ".gif", ".webp", ".ico", ".woff2",
}

// MinPasswordLength is the minimum required length for new passwords.
// This is only enforced when setting or changing passwords, not when
// validating existing passwords (to maintain backward compatibility).
const MinPasswordLength = 8

// MaxPasswordLength is the maximum length bcrypt can hash. Go's bcrypt
// implementation rejects passwords over 72 bytes rather than silently
// truncating them.
const MaxPasswordLength = 72

const (
	// Cache durations for HTTP responses, in seconds.
	cacheImmutableMaxAge = 365 * 24 * 60 * 60 // 1 year
	cacheShortMaxAge     = 5 * 60             // 5 minutes

	// authTokenMaxAge is the lifetime of the authToken cookie, in seconds.
	authTokenMaxAge = 7 * 24 * 60 * 60 // 1 week
)

func setupRouter() *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	gin.DisableConsoleColor()
	r := gin.Default()
	// The device is reached directly, not behind a reverse proxy, so don't
	// trust any X-Forwarded-For/X-Real-IP headers. Without this, gin trusts
	// all proxies by default and c.ClientIP() returns a client-controlled
	// value, letting a caller spoof their IP to evade the login rate limiter.
	if err := r.SetTrustedProxies(nil); err != nil {
		logger.Fatal().Err(err).Msg("failed to disable trusted proxies")
	}
	r.Use(gin_logger.SetLogger(
		gin_logger.WithLogger(func(*gin.Context, zerolog.Logger) zerolog.Logger {
			return *ginLogger
		}),
	))

	staticFS, err := fs.Sub(staticFiles, "static")
	if err != nil {
		logger.Fatal().Err(err).Msg("failed to get rooted static files subdirectory")
	}
	staticFileServer := http.StripPrefix("/static", statigz.FileServer(
		staticFS.(fs.ReadDirFS),
	))

	// Security headers middleware
	r.Use(func(c *gin.Context) {
		c.Header("X-Frame-Options", "DENY")
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("X-XSS-Protection", "1; mode=block")
		c.Next()
	})

	// Add a custom middleware to set cache headers for images
	// This is crucial for optimizing the initial welcome screen load time
	// By enabling caching, we ensure that pre-loaded images are stored in the browser cache
	// This allows for a smoother enter animation and improved user experience on the welcome screen
	r.Use(func(c *gin.Context) {
		if strings.HasPrefix(c.Request.URL.Path, "/static/assets/immutable/") {
			c.Header("Cache-Control", fmt.Sprintf("public, max-age=%d, immutable", cacheImmutableMaxAge))
			c.Next()
			return
		}

		if strings.HasPrefix(c.Request.URL.Path, "/static/") {
			ext := filepath.Ext(c.Request.URL.Path)
			if slices.Contains(cachableFileExtensions, ext) {
				c.Header("Cache-Control", fmt.Sprintf("public, max-age=%d", cacheShortMaxAge))
			}
		}

		c.Next()
	})

	r.GET("/robots.txt", func(c *gin.Context) {
		c.Header("Content-Type", "text/plain")
		c.Header("Cache-Control", fmt.Sprintf("public, max-age=%d, immutable", cacheImmutableMaxAge))
		c.String(http.StatusOK, "User-agent: *\nDisallow: /")
	})

	r.Any("/static/*w", func(c *gin.Context) {
		staticFileServer.ServeHTTP(c.Writer, c.Request)
	})

	// Public routes (no authentication required)
	r.POST("/auth/login-local", handleLogin)

	// We use this to determine if the device is setup
	r.GET("/device/status", handleDeviceStatus)

	// We use this to setup the device in the welcome page
	r.POST("/device/setup", handleSetup)

	// A Prometheus metrics endpoint.
	// Requires auth (cookie or basic auth) when password mode is enabled,
	// open when localAuthMode is noPassword (consistent with other endpoints).
	r.GET("/metrics", metricsAuthMiddleware(), gin.WrapH(promhttp.Handler()))

	r.POST("/api/rpc", handleAPIRPC)
	r.GET("/api/screenshot", handleAPIScreenshot)
	r.POST("/api/mcp", handleAPIMCP)

	// Developer mode protected routes
	developerModeRouter := r.Group("/developer/")
	developerModeRouter.Use(basicAuthProtectedMiddleware(true))
	{
		// pprof
		developerModeRouter.GET("/pprof/", gin.WrapF(pprof.Index))
		developerModeRouter.GET("/pprof/cmdline", gin.WrapF(pprof.Cmdline))
		developerModeRouter.GET("/pprof/profile", gin.WrapF(pprof.Profile))
		developerModeRouter.POST("/pprof/symbol", gin.WrapF(pprof.Symbol))
		developerModeRouter.GET("/pprof/symbol", gin.WrapF(pprof.Symbol))
		developerModeRouter.GET("/pprof/trace", gin.WrapF(pprof.Trace))
		developerModeRouter.GET("/pprof/allocs", gin.WrapH(pprof.Handler("allocs")))
		developerModeRouter.GET("/pprof/block", gin.WrapH(pprof.Handler("block")))
		developerModeRouter.GET("/pprof/goroutine", gin.WrapH(pprof.Handler("goroutine")))
		developerModeRouter.GET("/pprof/heap", gin.WrapH(pprof.Handler("heap")))
		developerModeRouter.GET("/pprof/mutex", gin.WrapH(pprof.Handler("mutex")))
		developerModeRouter.GET("/pprof/threadcreate", gin.WrapH(pprof.Handler("threadcreate")))

		logging.AttachSSEHandler(developerModeRouter)
	}

	// Protected routes (allows both password and noPassword modes)
	protected := r.Group("/")
	protected.Use(protectedMiddleware())
	{
		protected.GET(localSignalingPath, handleLocalWebRTCSignal)
		protected.GET("/webrtc/stats", handleWebRTCStats)
		protected.POST("/cloud/register", handleCloudRegister)
		protected.GET("/cloud/state", handleCloudState)
		protected.GET("/device", handleDevice)
		protected.POST("/auth/logout", handleLogout)

		protected.POST("/auth/password-local", handleCreatePassword)
		protected.PUT("/auth/password-local", handleUpdatePassword)
		protected.DELETE("/auth/local-password", handleDeletePassword)
		protected.POST("/storage/upload", handleUploadHttp)

		protected.POST("/device/send-wol/:mac-addr", handleSendWOLMagicPacket)

		protected.GET("/diagnostics", handleDiagnosticsDownload)
	}

	// JSON-RPC over HTTP for scripts and automation without a WebRTC session.
	r.POST("/api/rpc", apiAuthMiddleware(), handleAPIRPC)

	// Catch-all route for SPA
	r.NoRoute(func(c *gin.Context) {
		if c.Request.Method == "GET" && c.NegotiateFormat(gin.MIMEHTML) == gin.MIMEHTML {
			c.FileFromFS("/", http.FS(staticFS))
			return
		}
		c.Status(http.StatusNotFound)
	})

	return r
}

const localSignalingPath = "/webrtc/signaling/client"

// TODO: support multiple sessions?
var currentSession *Session

var (
	pingMessage = []byte("ping")
	pongMessage = []byte("pong")
)

func handleLocalWebRTCSignal(c *gin.Context) {
	// get the source from the request
	source := c.ClientIP()
	connectionID := uuid.New().String()

	scopedLogger := websocketLogger.With().
		Str("component", "websocket").
		Str("source", source).
		Str("sourceType", "local").
		Logger()

	scopedLogger.Info().Msg("new websocket connection established")

	// Create WebSocket options with InsecureSkipVerify to bypass origin check
	wsOptions := &websocket.AcceptOptions{
		InsecureSkipVerify: true, // Allow connections from any origin
		OnPingReceived: func(ctx context.Context, payload []byte) bool {
			scopedLogger.Debug().Bytes("payload", payload).Msg("ping frame received")

			metricConnectionTotalPingReceivedCount.WithLabelValues("local", source).Inc()
			metricConnectionLastPingReceivedTimestamp.WithLabelValues("local", source).SetToCurrentTime()

			return true
		},
	}

	wsCon, err := websocket.Accept(c.Writer, c.Request, wsOptions)
	if err != nil {
		scopedLogger.Warn().Err(err).Msg("failed to accept websocket connection")
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to establish WebSocket connection"})
		return
	}

	// Now use conn for websocket operations
	defer wsCon.Close(websocket.StatusNormalClosure, "")

	err = wsjson.Write(context.Background(), wsCon, gin.H{"type": "device-metadata", "data": gin.H{"deviceVersion": builtAppVersion}})
	if err != nil {
		scopedLogger.Warn().Err(err).Msg("failed to write device metadata")
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to send device metadata"})
		return
	}

	localAuthToken, _ := c.Cookie("authToken")
	externalIP := externalIPFromHost(c.Request.Host, ownIPAddrs())
	err = handleWebRTCSignalWsMessages(wsCon, false, source, connectionID, localAuthToken, externalIP, &scopedLogger)
	if err != nil {
		scopedLogger.Warn().Err(err).Msg("websocket session ended with error")
	}
}

func ownIPAddrs() []netip.Addr {
	ifaceAddrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	addrs := make([]netip.Addr, 0, len(ifaceAddrs))
	for _, ifaceAddr := range ifaceAddrs {
		ipNet, ok := ifaceAddr.(*net.IPNet)
		if !ok {
			continue
		}
		if addr, ok := netip.AddrFromSlice(ipNet.IP); ok {
			addrs = append(addrs, addr.Unmap())
		}
	}
	return addrs
}

func externalIPFromHost(host string, ownAddrs []netip.Addr) string {
	if hostOnly, _, err := net.SplitHostPort(host); err == nil {
		host = hostOnly
	}
	addr, err := netip.ParseAddr(host)
	if err != nil || !addr.Is4() || len(ownAddrs) == 0 || slices.Contains(ownAddrs, addr) {
		return ""
	}
	return addr.String()
}

func handleWebRTCSignalWsMessages(
	wsCon *websocket.Conn,
	isCloudConnection bool,
	source string,
	connectionID string,
	localAuthToken string,
	localExternalIP string,
	scopedLogger *zerolog.Logger,
) error {
	runCtx, cancelRun := context.WithCancel(context.Background())
	defer func() {
		if isCloudConnection {
			setCloudConnectionState(CloudConnectionStateDisconnected)
		}
		cancelRun()
	}()

	// connection type
	var sourceType string
	if isCloudConnection {
		sourceType = "cloud"
	} else {
		sourceType = "local"
	}

	l := scopedLogger.With().
		Str("source", source).
		Str("sourceType", sourceType).
		Str("connectionID", connectionID).
		Logger()

	l.Info().Msg("new websocket connection established")

	go func() {
		for {
			time.Sleep(WebsocketPingInterval)

			if ctxErr := runCtx.Err(); ctxErr != nil {
				if !errors.Is(ctxErr, context.Canceled) {
					l.Warn().Str("error", ctxErr.Error()).Msg("websocket connection closed")
				} else {
					l.Trace().Str("error", ctxErr.Error()).Msg("websocket connection closed as the context was canceled")
				}
				return
			}

			// set the timer for the ping duration
			timer := prometheus.NewTimer(prometheus.ObserverFunc(func(v float64) {
				metricConnectionLastPingDuration.WithLabelValues(sourceType, source).Set(v)
				metricConnectionPingDuration.WithLabelValues(sourceType, source).Observe(v)
			}))

			l.Trace().Msg("sending ping frame")
			err := wsCon.Ping(runCtx)
			if err != nil {
				l.Warn().Str("error", err.Error()).Msg("websocket ping error")
				cancelRun()
				return
			}

			// dont use `defer` here because we want to observe the duration of the ping
			duration := timer.ObserveDuration()

			metricConnectionTotalPingSentCount.WithLabelValues(sourceType, source).Inc()
			metricConnectionLastPingTimestamp.WithLabelValues(sourceType, source).SetToCurrentTime()

			l.Trace().Str("duration", duration.String()).Msg("received pong frame")
		}
	}()

	if isCloudConnection {
		// create a channel to receive the disconnect event, once received, we cancelRun
		cloudDisconnectChan = make(chan error)
		defer func() {
			close(cloudDisconnectChan)
			cloudDisconnectChan = nil
		}()
		go func() {
			for err := range cloudDisconnectChan {
				if err == nil {
					continue
				}
				cloudLogger.Info().Err(err).Msg("disconnecting from cloud due to")
				cancelRun()
			}
		}()
	}

	for {
		typ, msg, err := wsCon.Read(runCtx)
		if err != nil {
			l.Warn().Str("error", err.Error()).Msg("websocket read error")
			return err
		}
		if typ != websocket.MessageText {
			// ignore non-text messages
			continue
		}

		var message struct {
			Type string          `json:"type"`
			Data json.RawMessage `json:"data"`
		}

		if bytes.Equal(msg, pingMessage) {
			l.Info().Str("message", string(msg)).Msg("ping message received")
			err = wsCon.Write(context.Background(), websocket.MessageText, pongMessage)
			if err != nil {
				l.Warn().Str("error", err.Error()).Msg("unable to write pong message")
				return err
			}

			metricConnectionTotalPingReceivedCount.WithLabelValues(sourceType, source).Inc()
			metricConnectionLastPingReceivedTimestamp.WithLabelValues(sourceType, source).SetToCurrentTime()

			continue
		}

		err = json.Unmarshal(msg, &message)
		if err != nil {
			l.Warn().Str("error", err.Error()).Msg("unable to parse ws message")
			continue
		}

		if message.Type == "offer" {
			l.Info().Msg("new session request received")
			if !isCloudConnection && !localSignalingTokenValid(localAuthToken) {
				l.Info().Msg("local login of this signaling connection is not valid, closing it")
				_ = wsCon.Close(signalingStatusSessionExpired, "session expired")
				return nil
			}
			var req WebRTCSessionRequest
			err = json.Unmarshal(message.Data, &req)
			if err != nil {
				l.Warn().Str("error", err.Error()).Msg("unable to parse session request data")
				continue
			}
			if !isCloudConnection {
				req.IP = localExternalIP
			}

			if req.OidcGoogle != "" {
				l.Info().Str("oidcGoogle", req.OidcGoogle).Msg("new session request with OIDC Google")
			}

			metricConnectionSessionRequestCount.WithLabelValues(sourceType, source).Inc()
			metricConnectionLastSessionRequestTimestamp.WithLabelValues(sourceType, source).SetToCurrentTime()
			err = handleSessionRequest(runCtx, wsCon, req, isCloudConnection, source, &l)
			if err != nil {
				l.Warn().Str("error", err.Error()).Msg("error starting new session")
				continue
			}
		} else if message.Type == "new-ice-candidate" {
			l.Info().Str("data", string(message.Data)).Msg("The client sent us a new ICE candidate")
			var candidate webrtc.ICECandidateInit

			// Attempt to unmarshal as a ICECandidateInit
			if err := json.Unmarshal(message.Data, &candidate); err != nil {
				l.Warn().Str("error", err.Error()).Msg("unable to parse incoming ICE candidate data")
				continue
			}

			if candidate.Candidate == "" {
				l.Warn().Msg("empty incoming ICE candidate, skipping")
				continue
			}

			l.Info().Str("data", fmt.Sprintf("%v", candidate)).Msg("unmarshalled incoming ICE candidate")

			if currentSession == nil {
				l.Warn().Msg("no current session, skipping incoming ICE candidate")
				continue
			}

			l.Info().Str("data", fmt.Sprintf("%v", candidate)).Msg("adding incoming ICE candidate to current session")
			if err = currentSession.peerConnection.AddICECandidate(candidate); err != nil {
				l.Warn().Str("error", err.Error()).Msg("failed to add incoming ICE candidate to our peer connection")
			}
		}
	}
}

func handleLogin(c *gin.Context) {
	if config.LocalAuthMode == "noPassword" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Login is disabled in noPassword mode"})
		return
	}

	if allowed, retryAfter := passwordRateLimiter.IsAllowed(c.ClientIP()); !allowed {
		sendTooManyAttemptsThenAbort(c, retryAfter)
		return
	}

	var req LoginRequest

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return
	}

	switch result, retryAfter := checkPassword(c, req.Password); result {
	case passwordLockedOut:
		sendTooManyAttemptsThenAbort(c, retryAfter)
		return
	case passwordWrong:
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Invalid password"})
		return
	}

	token := uuid.New().String()
	setLocalAuthToken(token)

	if err := SaveConfig(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save configuration"})
		return
	}

	// Set the cookie
	c.SetCookie("authToken", token, authTokenMaxAge, "/", "", false, true)

	c.JSON(http.StatusOK, gin.H{"message": "Login successful"})
}

func handleLogout(c *gin.Context) {
	setLocalAuthToken("")
	if err := SaveConfig(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save configuration"})
		return
	}

	// Clear the auth cookie
	c.SetCookie("authToken", "", -1, "/", "", false, true)
	c.JSON(http.StatusOK, gin.H{"message": "Logout successful"})
}

func protectedMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if config.LocalAuthMode == "noPassword" {
			c.Next()
			return
		}

		switch checkLocalAuthCookie(c) {
		case localAuthCookieExpired:
			sendSessionExpiredThenAbort(c)
			return
		case localAuthCookieInvalid:
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
			c.Abort()
			return
		}

		if c.FullPath() != localSignalingPath {
			recordLocalAuthActivity()
		}
		c.Next()
	}
}

func sendErrorJsonThenAbort(c *gin.Context, status int, message string) {
	c.JSON(status, gin.H{"error": message})
	c.Abort()
}

// metricsAuthMiddleware authenticates the /metrics endpoint using either the
// session cookie or HTTP basic auth (for Prometheus scrape configs). When
// localAuthMode is noPassword, all requests are allowed through — consistent
// with every other endpoint on the device.
func metricsAuthMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if config.LocalAuthMode == "noPassword" {
			c.Next()
			return
		}

		if checkLocalAuthCookie(c) == localAuthCookieValid {
			c.Next()
			return
		}

		// Fall back to basic auth (Prometheus scraper)
		_, password, ok := c.Request.BasicAuth()
		if ok {
			switch result, retryAfter := checkPassword(c, password); result {
			case passwordLockedOut:
				sendTooManyAttemptsThenAbort(c, retryAfter)
				return
			case passwordCorrect:
				c.Next()
				return
			}
		}

		c.Header("WWW-Authenticate", `Basic realm="JetKVM Metrics"`)
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		c.Abort()
	}
}

func basicAuthProtectedMiddleware(requireDeveloperMode bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		if requireDeveloperMode {
			devModeState, err := rpcGetDevModeState()
			if err != nil {
				sendErrorJsonThenAbort(c, http.StatusInternalServerError, "Failed to get developer mode state")
				return
			}

			if !devModeState.Enabled {
				sendErrorJsonThenAbort(c, http.StatusUnauthorized, "Developer mode is not enabled")
				return
			}
		}

		if config.LocalAuthMode == "noPassword" {
			sendErrorJsonThenAbort(c, http.StatusForbidden, "The resource is not available in noPassword mode")
			return
		}

		// calculate basic auth credentials
		_, password, ok := c.Request.BasicAuth()
		if !ok {
			c.Header("WWW-Authenticate", "Basic realm=\"JetKVM\"")
			sendErrorJsonThenAbort(c, http.StatusUnauthorized, "Basic auth is required")
			return
		}

		switch result, retryAfter := checkPassword(c, password); result {
		case passwordLockedOut:
			sendTooManyAttemptsThenAbort(c, retryAfter)
			return
		case passwordWrong:
			sendErrorJsonThenAbort(c, http.StatusUnauthorized, "Invalid password")
			return
		}

		c.Next()
	}
}

// apiAuthMiddleware gates the routes meant for scripts and automation (CI,
// HIL test rigs, an MCP server). In noPassword mode it lets requests through
// with no credentials, same trusted-network assumption as the cookie-protected
// routes. In password mode it takes HTTP Basic Auth against the device
// password with the username ignored (so a script can just
// `curl -u api:<password>`), and nothing else: the UI does its JSON-RPC over
// WebRTC and never needs the session cookie here.
func apiAuthMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if apiCredentialsOK(c) {
			c.Next()
		}
	}
}

// sessionOrAPIAuthMiddleware also takes the session cookie protectedMiddleware
// checks, so an already-logged-in tab can load the URL directly, and leaves
// everything else to the same credential check. For routes a browser loads,
// like the screenshot URLs.
//
//nolint:unused // #1553 registers the screenshot routes with it; drop this once the two merge.
func sessionOrAPIAuthMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if authToken, err := c.Cookie("authToken"); err == nil && authToken != "" && authToken == config.LocalAuthToken {
			c.Next()
			return
		}
		if apiCredentialsOK(c) {
			c.Next()
		}
	}
}

// apiCredentialsOK is the one place API credentials are checked. It returns
// true in noPassword mode or for the right Basic Auth password; otherwise it
// has written the 401 or 429 reply and aborted the request.
func apiCredentialsOK(c *gin.Context) bool {
	if config.LocalAuthMode == "noPassword" {
		return true
	}

	_, password, ok := c.Request.BasicAuth()
	if !ok {
		c.Header("WWW-Authenticate", "Basic realm=\"JetKVM\"")
		sendErrorJsonThenAbort(c, http.StatusUnauthorized, "Basic auth is required")
		return false
	}

	// Same per-IP lockout as the login form, so the API is no faster
	// way to guess the password.
	ip := c.ClientIP()
	if allowed, retryAfter := passwordRateLimiter.IsAllowed(ip); !allowed {
		c.Header("Retry-After", fmt.Sprintf("%d", retryAfter))
		sendErrorJsonThenAbort(c, http.StatusTooManyRequests, "Too many failed attempts. Please try again later.")
		return false
	}
	if !apiPasswordOK(password) {
		passwordRateLimiter.RecordFailure(ip)
		sendErrorJsonThenAbort(c, http.StatusUnauthorized, "Invalid password")
		return false
	}
	passwordRateLimiter.RecordSuccess(ip)
	return true
}

// A bcrypt check takes most of a second on the device, so a verified password
// is remembered as a digest and reused until the stored hash changes.
var apiAuthCache struct {
	sync.Mutex
	hash   string
	digest [sha256.Size]byte
}

func apiPasswordOK(password string) bool {
	// One read of the stored hash: the password is verified against it and
	// cached under it, so a password change during the bcrypt check cannot
	// leave the old password cached under the new hash.
	hash := config.HashedPassword
	digest := sha256.Sum256([]byte(password))
	apiAuthCache.Lock()
	hit := apiAuthCache.hash == hash && subtle.ConstantTimeCompare(digest[:], apiAuthCache.digest[:]) == 1
	apiAuthCache.Unlock()
	if hit {
		return true
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil {
		return false
	}
	apiAuthCache.Lock()
	apiAuthCache.hash, apiAuthCache.digest = hash, digest
	apiAuthCache.Unlock()
	return true
}

func getBindAddress(listenPort int) string {
	// Determine the binding address based on the config
	var bindAddress string
	useIPv4 := config.NetworkConfig.IPv4Mode.String != "disabled"
	useIPv6 := config.NetworkConfig.IPv6Mode.String != "disabled"

	if config.LocalLoopbackOnly {
		if useIPv4 && useIPv6 {
			bindAddress = fmt.Sprintf("localhost:%d", listenPort)
		} else if useIPv4 {
			bindAddress = fmt.Sprintf("127.0.0.1:%d", listenPort)
		} else if useIPv6 {
			bindAddress = fmt.Sprintf("[::1]:%d", listenPort)
		}
	} else {
		if useIPv4 && useIPv6 {
			bindAddress = fmt.Sprintf(":%d", listenPort)
		} else if useIPv4 {
			bindAddress = fmt.Sprintf("0.0.0.0:%d", listenPort)
		} else if useIPv6 {
			bindAddress = fmt.Sprintf("[::]:%d", listenPort)
		}
	}
	return bindAddress
}

const webReadHeaderTimeout = 10 * time.Second

func RunWebServer() {
	r := setupRouter()
	go runLocalAuthExpirySweeper()

	// Determine the binding address based on the config
	bindAddress := getBindAddress(80) // default port

	logger.Info().Str("bindAddress", bindAddress).Bool("loopbackOnly", config.LocalLoopbackOnly).Msg("Starting web server")
	server := &http.Server{
		Addr:              bindAddress,
		Handler:           r.Handler(),
		ReadHeaderTimeout: webReadHeaderTimeout,
	}
	if err := server.ListenAndServe(); err != nil {
		panic(err)
	}
}

// handleWebRTCStats answers the timing log (internal/timinglog) for
// timing=<action>: "start" starts an empty log first, "stop" stops the log
// first, and each other action only reads.
func handleWebRTCStats(c *gin.Context) {
	action, ok := c.GetQuery("timing")
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "the timing query is required"})
		return
	}
	c.JSON(http.StatusOK, timinglog.Answer(action))
}

func handleDevice(c *gin.Context) {
	response := LocalDevice{
		AuthMode:     &config.LocalAuthMode,
		DeviceID:     GetDeviceID(),
		LoopbackOnly: config.LocalLoopbackOnly,
	}

	c.JSON(http.StatusOK, response)
}

func handleCreatePassword(c *gin.Context) {
	if config.HashedPassword != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Password already set"})
		return
	}

	// We only allow users with noPassword mode to set a new password
	// Users with password mode are not allowed to set a new password without providing the old password
	// We have a PUT endpoint for changing the password, use that instead
	if config.LocalAuthMode != "noPassword" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Password mode is not enabled"})
		return
	}

	var req SetPasswordRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.Password == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request"})
		return
	}

	if len(req.Password) < MinPasswordLength {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Password must be at least 8 characters"})
		return
	}

	if len(req.Password) > MaxPasswordLength {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Password must be at most 72 characters"})
		return
	}

	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to hash password"})
		return
	}

	config.HashedPassword = string(hashedPassword)
	token := uuid.New().String()
	setLocalAuthToken(token)
	config.LocalAuthMode = "password"
	if err := SaveConfig(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save configuration"})
		return
	}

	// Set the cookie
	c.SetCookie("authToken", token, authTokenMaxAge, "/", "", false, true)

	c.JSON(http.StatusCreated, gin.H{"message": "Password set successfully"})
}

func handleUpdatePassword(c *gin.Context) {
	if config.HashedPassword == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Password is not set"})
		return
	}

	// We only allow users with password mode to change their password
	// Users with noPassword mode are not allowed to change their password
	if config.LocalAuthMode != "password" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Password mode is not enabled"})
		return
	}

	var req ChangePasswordRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.OldPassword == "" || req.NewPassword == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request"})
		return
	}

	// Validate new password length (not old password - may be shorter from before this requirement)
	if len(req.NewPassword) < MinPasswordLength {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Password must be at least 8 characters"})
		return
	}

	if len(req.NewPassword) > MaxPasswordLength {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Password must be at most 72 characters"})
		return
	}

	if err := bcrypt.CompareHashAndPassword([]byte(config.HashedPassword), []byte(req.OldPassword)); err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Incorrect old password"})
		return
	}

	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(req.NewPassword), bcrypt.DefaultCost)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to hash new password"})
		return
	}

	config.HashedPassword = string(hashedPassword)
	token := uuid.New().String()
	setLocalAuthToken(token)
	if err := SaveConfig(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save configuration"})
		return
	}

	// Set the cookie
	c.SetCookie("authToken", token, authTokenMaxAge, "/", "", false, true)

	c.JSON(http.StatusOK, gin.H{"message": "Password updated successfully"})
}

func handleDeletePassword(c *gin.Context) {
	if config.HashedPassword == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Password is not set"})
		return
	}

	if config.LocalAuthMode != "password" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Password mode is not enabled"})
		return
	}

	var req LoginRequest // Reusing LoginRequest struct for password
	if err := c.ShouldBindJSON(&req); err != nil || req.Password == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request"})
		return
	}

	if err := bcrypt.CompareHashAndPassword([]byte(config.HashedPassword), []byte(req.Password)); err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Incorrect password"})
		return
	}

	// Disable password
	config.HashedPassword = ""
	setLocalAuthToken("")
	config.LocalAuthMode = "noPassword"
	if err := SaveConfig(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save configuration"})
		return
	}

	c.SetCookie("authToken", "", -1, "/", "", false, true)

	c.JSON(http.StatusOK, gin.H{"message": "Password disabled successfully"})
}

func handleDeviceStatus(c *gin.Context) {
	// Add CORS headers to allow cross-origin requests
	// This is safe because device/status is a public endpoint
	c.Header("Access-Control-Allow-Origin", "*")
	c.Header("Access-Control-Allow-Methods", "GET, OPTIONS")
	c.Header("Access-Control-Allow-Headers", "Content-Type")

	// Handle preflight requests
	if c.Request.Method == "OPTIONS" {
		c.AbortWithStatus(http.StatusNoContent)
		return
	}

	response := DeviceStatus{
		IsSetup: config.LocalAuthMode != "",
		SKU:     GetDeviceSKU(),
	}

	c.JSON(http.StatusOK, response)
}

func handleCloudState(c *gin.Context) {
	response := CloudState{
		Connected: config.CloudToken != "",
		URL:       config.CloudURL,
		AppURL:    config.CloudAppURL,
	}

	c.JSON(http.StatusOK, response)
}

func handleSetup(c *gin.Context) {
	// Check if the device is already set up
	if config.LocalAuthMode != "" || config.HashedPassword != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Device is already set up"})
		return
	}

	ip := c.ClientIP()
	if allowed, retryAfter := passwordRateLimiter.IsAllowed(ip); !allowed {
		c.Header("Retry-After", fmt.Sprintf("%d", retryAfter))
		c.JSON(http.StatusTooManyRequests, gin.H{
			"error":       "Too many failed attempts. Please try again later.",
			"retry_after": retryAfter,
		})
		return
	}

	var req SetupRequest

	if err := c.ShouldBindJSON(&req); err != nil {
		passwordRateLimiter.RecordFailure(ip)
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return
	}

	if req.LocalAuthMode != "password" && req.LocalAuthMode != "noPassword" {
		passwordRateLimiter.RecordFailure(ip)
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid localAuthMode"})
		return
	}

	config.LocalAuthMode = req.LocalAuthMode

	if req.LocalAuthMode == "password" {
		if req.Password == "" {
			passwordRateLimiter.RecordFailure(ip)
			c.JSON(http.StatusBadRequest, gin.H{"error": "Password is required for password mode"})
			return
		}

		if len(req.Password) < MinPasswordLength {
			passwordRateLimiter.RecordFailure(ip)
			c.JSON(http.StatusBadRequest, gin.H{"error": "Password must be at least 8 characters"})
			return
		}

		if len(req.Password) > MaxPasswordLength {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Password must be at most 72 characters"})
			return
		}

		// Hash the password
		hashedPassword, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to hash password"})
			return
		}

		config.HashedPassword = string(hashedPassword)
		token := uuid.New().String()
		setLocalAuthToken(token)

		// Set the cookie
		c.SetCookie("authToken", token, authTokenMaxAge, "/", "", false, true)
	} else {
		// For noPassword mode, ensure the password field is empty
		config.HashedPassword = ""
		setLocalAuthToken("")
	}

	err := SaveConfig()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save config"})
		return
	}

	updateMdnsTXT()

	c.JSON(http.StatusOK, gin.H{"message": "Device setup completed successfully"})
}

func handleSendWOLMagicPacket(c *gin.Context) {
	inputMacAddr := c.Param("mac-addr")
	macAddr, err := net.ParseMAC(inputMacAddr)
	if err != nil {
		logger.Warn().Err(err).Str("inputMacAddr", inputMacAddr).Msg("Invalid MAC address provided")
		c.String(http.StatusBadRequest, "Invalid mac address provided")
		return
	}

	macAddrString := macAddr.String()
	broadcastIP := c.Query("broadcastIP")
	err = rpcSendWOLMagicPacket(macAddrString, broadcastIP)
	if err != nil {
		logger.Warn().Err(err).Str("macAddrString", macAddrString).Msg("Failed to send WOL magic packet")
		c.String(http.StatusInternalServerError, "Failed to send WOL to %s: %v", macAddrString, err)
		return
	}

	c.String(http.StatusOK, "WOL sent to %s ", macAddr)
}

func handleDiagnosticsDownload(c *gin.Context) {
	pr, pw := io.Pipe()

	go func() {
		defer pw.Close()

		zw := zip.NewWriter(pw)

		// 1. Application log (full, no truncation)
		if err := addFileToZip(zw, "app.log", supervisor.AppLogPath); err != nil {
			logger.Warn().Err(err).Msg("failed to add app log to diagnostics zip")
		}

		// 2. System diagnostics
		var diagBuf bytes.Buffer
		diag := diagnostics.New(diagnostics.Options{
			Writer: &diagBuf,
			GetSessionInfo: func() diagnostics.SessionInfo {
				info := diagnostics.SessionInfo{
					ActiveSessions:    getActiveSessions(),
					HasCurrentSession: currentSession != nil,
				}
				if currentSession != nil {
					sessionInfo := currentSession.GetDiagnosticsInfo()
					info.ICEConnectionState = sessionInfo.ICEConnectionState
					info.SignalingState = sessionInfo.SignalingState
					info.ConnectionState = sessionInfo.ConnectionState
					info.DataChannels = sessionInfo.DataChannels
				}
				return info
			},
		})
		diag.LogAll("download")
		if err := addBytesToZip(zw, "system-diagnostics.txt", diagBuf.Bytes()); err != nil {
			logger.Warn().Err(err).Msg("failed to add system diagnostics to zip")
		}

		// 3. All crash dumps (full content)
		if entries, err := filepath.Glob(filepath.Join(supervisor.ErrorDumpDir, "jetkvm-*.log")); err == nil {
			for _, path := range entries {
				if err := addFileToZip(zw, "crashes/"+filepath.Base(path), path); err != nil {
					logger.Warn().Err(err).Str("path", path).Msg("failed to add crash dump to zip")
				}
			}
		}

		// 4. Configuration (with secrets redacted)
		redactedConfig := *config
		redactedConfig.CloudToken = ""
		redactedConfig.LocalAuthToken = ""
		redactedConfig.HashedPassword = ""
		redactedConfig.GoogleIdentity = ""
		if configData, err := json.MarshalIndent(redactedConfig, "", "  "); err == nil {
			if err := addBytesToZip(zw, "config.json", configData); err != nil {
				logger.Warn().Err(err).Msg("failed to add config to zip")
			}
		}

		// Close ZIP writer to write central directory (required for valid ZIP)
		if err := zw.Close(); err != nil {
			logger.Error().Err(err).Msg("failed to finalize diagnostics zip")
		}
	}()

	filename := fmt.Sprintf("jetkvm-diagnostics-%s.zip", time.Now().Format("20060102-150405"))
	extraHeaders := map[string]string{
		"Content-Disposition": fmt.Sprintf("attachment; filename=%s", filename),
	}

	c.DataFromReader(http.StatusOK, -1, "application/zip", pr, extraHeaders)
}

func addFileToZip(zw *zip.Writer, name, srcPath string) error {
	f, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer f.Close()

	w, err := zw.Create(name)
	if err != nil {
		return err
	}

	_, err = io.Copy(w, f)
	return err
}

func addBytesToZip(zw *zip.Writer, name string, data []byte) error {
	w, err := zw.Create(name)
	if err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}
