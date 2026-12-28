package kvm

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jetkvm/kvm/internal/hidrpc"
)

type APIRole string

const (
	APIRoleView    APIRole = "view"
	APIRoleControl APIRole = "control"
	APIRoleAdmin   APIRole = "admin"
	APIRoleWebUI   APIRole = "webui"
)

var apiRoleRank = map[APIRole]int{APIRoleView: 1, APIRoleControl: 2, APIRoleAdmin: 3}

func (r APIRole) allows(need APIRole) bool {
	return apiRoleRank[need] > 0 && apiRoleRank[r] >= apiRoleRank[need]
}

func (h RPCHandler) role() APIRole {
	if h.Role == "" {
		return APIRoleAdmin
	}
	return h.Role
}

type APIToken struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Role       APIRole    `json:"role"`
	Client     string     `json:"client"`
	Hash       string     `json:"hash"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`

	// Only set on the request copy. An MCP pause invalidates pending work
	// even if a person resumes access before that work completes.
	mcpGeneration uint64
}

type APIAccessConfig struct {
	Enabled     bool       `json:"enabled"`
	MCPDisabled bool       `json:"mcp_disabled,omitempty"` // Preserve access on existing installations.
	Tokens      []APIToken `json:"tokens"`
}

func (a APIAccessConfig) mcpEnabled() bool {
	return a.Enabled && !a.MCPDisabled
}

type APITokenInfo struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Role       APIRole    `json:"role"`
	Client     string     `json:"client"`
	LastUsedAt *time.Time `json:"lastUsedAt"`
	ExpiresAt  *time.Time `json:"expiresAt"`
}

type APIAccessState struct {
	Enabled       bool           `json:"enabled"`
	MCPEnabled    bool           `json:"mcpEnabled"`
	PersonControl bool           `json:"personControl"`
	Tokens        []APITokenInfo `json:"tokens"`
}

type APITokenCreated struct {
	ID    string `json:"id"`
	Token string `json:"token"`
}

type APIPointer struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

type APIActivity struct {
	Token    string      `json:"token"`
	Client   string      `json:"client"`
	Action   string      `json:"action"`
	Pointer  *APIPointer `json:"pointer,omitempty"`
	Click    bool        `json:"click,omitempty"`
	DragFrom *APIPointer `json:"dragFrom,omitempty"`
}

const (
	apiTokenPrefix          = "jk_"
	apiTokenNameMaxLength   = 64
	apiLastUsedSaveInterval = time.Hour
	apiHumanInputHold       = 5 * time.Second
	apiTokenMaxExpiryDays   = 3650
	apiPointerEventInterval = 50 * time.Millisecond
	apiAbsMouseMax          = 32767

	apiErrUnauthorized = -32001
	apiErrForbidden    = -32002
	apiErrDisabled     = -32004
	apiErrHumanInput   = -32005
)

type apiError struct {
	Status  int
	Code    int
	Message string
	Data    string
}

func (e *apiError) Error() string { return e.Message }

var (
	apiAccessMu     sync.Mutex
	mcpGeneration   = uint64(1) // Protected by apiAccessMu. Zero is reserved for HTTP scripts.
	apiLastUsed     = map[string]time.Time{}
	lastHumanInput  atomic.Pointer[time.Time]
	lastAPIPointer  atomic.Pointer[time.Time]
	personControlBy atomic.Pointer[Session]
	apiSaveConfig   = SaveConfig
	apiNow          = time.Now
)

func personHasControl() bool {
	holder := personControlBy.Load()
	return holder != nil && holder.acceptsInput()
}

func rpcSetPersonControl(session *Session, held bool) error {
	sessionSwitchMu.Lock()
	defer sessionSwitchMu.Unlock()
	if session == nil || session != currentSession || !session.acceptsInput() {
		return context.Canceled
	}
	if held {
		personControlBy.Store(session)
	} else {
		personControlBy.Store(nil)
	}
	apiLogger.Info().Bool("held", held).Msg("person control changed")
	apiAccessMu.Lock()
	announceAPIAccessStateLocked()
	apiAccessMu.Unlock()
	return nil
}

func releasePersonControl(session *Session) {
	personControlBy.CompareAndSwap(session, nil)
}

func recordHumanInput() {
	now := apiNow()
	lastHumanInput.Store(&now)
}

func recordHumanMouseMove() {
	if last := lastHumanInput.Load(); last != nil && apiNow().Sub(*last) < apiHumanInputHold {
		recordHumanInput()
	}
}

func recordHumanMouseReport(buttons uint8) {
	if buttons != 0 {
		recordHumanInput()
		return
	}
	recordHumanMouseMove()
}

func rpcIsMouseMove(method string, params map[string]any) bool {
	if method != "absMouseReport" && method != "relMouseReport" {
		return false
	}
	buttons, _ := params["buttons"].(float64)
	return buttons == 0
}

func reportAPIActivity(token *APIToken, action string, pointer *APIPointer, click bool) {
	sendAPIActivity(APIActivity{Token: token.Name, Client: token.Client, Action: action, Pointer: pointer, Click: click})
}

func reportAPIDrag(token *APIToken, action string, from, to *APIPointer) {
	sendAPIActivity(APIActivity{Token: token.Name, Client: token.Client, Action: action, Pointer: to, Click: true, DragFrom: from})
}

func sendAPIActivity(activity APIActivity) {
	session := currentSession
	if session == nil {
		return
	}
	if activity.Pointer != nil && !activity.Click {
		now := time.Now()
		if last := lastAPIPointer.Load(); last != nil && now.Sub(*last) < apiPointerEventInterval {
			return
		}
		lastAPIPointer.Store(&now)
	}
	writeJSONRPCEvent("apiActivity", activity, session)
}

func apiInputActivity(method string, params map[string]any) (string, *APIPointer, bool) {
	switch method {
	case "absMouseReport":
		x, _ := params["x"].(float64)
		y, _ := params["y"].(float64)
		buttons, _ := params["buttons"].(float64)
		pointer := &APIPointer{X: x / apiAbsMouseMax, Y: y / apiAbsMouseMax}
		if buttons != 0 {
			return "Pressed a mouse button", pointer, true
		}
		return "Moved the pointer", pointer, false
	case "relMouseReport":
		return "Moved the mouse", nil, false
	case "wheelReport":
		return "Scrolled", nil, false
	case "wakeHost":
		return "Sent a wake signal", nil, false
	default:
		return "Pressed keys", nil, false
	}
}

func announceAPIAccessStateLocked() {
	writeJSONRPCEvent("apiAccessState", map[string]bool{
		"enabled":       config.APIAccess.Enabled,
		"mcpEnabled":    config.APIAccess.mcpEnabled(),
		"personControl": personHasControl(),
	}, currentSession)
}

func hashAPIToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func randomHex(bytes int) (string, error) {
	buf := make([]byte, bytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func replaceAPITokens(mutate func(tokens []APIToken) []APIToken) error {
	previous := config.APIAccess.Tokens
	next := mutate(append([]APIToken(nil), previous...))
	config.APIAccess.Tokens = next
	if err := apiSaveConfig(); err != nil {
		config.APIAccess.Tokens = previous
		return fmt.Errorf("failed to save API tokens: %w", err)
	}
	return nil
}

func rpcGetAPIAccess() APIAccessState {
	ensureConfigLoaded()
	apiAccessMu.Lock()
	defer apiAccessMu.Unlock()

	state := APIAccessState{
		Enabled:       config.APIAccess.Enabled,
		MCPEnabled:    config.APIAccess.mcpEnabled(),
		PersonControl: personHasControl(),
		Tokens:        make([]APITokenInfo, 0, len(config.APIAccess.Tokens)),
	}
	for _, token := range config.APIAccess.Tokens {
		info := APITokenInfo{
			ID:         token.ID,
			Name:       token.Name,
			Role:       token.Role,
			Client:     token.Client,
			LastUsedAt: token.LastUsedAt,
			ExpiresAt:  token.ExpiresAt,
		}
		if used, ok := apiLastUsed[token.ID]; ok {
			info.LastUsedAt = &used
		}
		state.Tokens = append(state.Tokens, info)
	}
	return state
}

func rpcSetAPIAccessEnabled(enabled bool) error {
	ensureConfigLoaded()
	apiAccessMu.Lock()
	defer apiAccessMu.Unlock()

	previous := config.APIAccess.Enabled
	config.APIAccess.Enabled = enabled
	if err := apiSaveConfig(); err != nil {
		config.APIAccess.Enabled = previous
		return fmt.Errorf("failed to save API access state: %w", err)
	}
	apiLogger.Info().Bool("enabled", enabled).Msg("API access changed")
	announceAPIAccessStateLocked()
	return nil
}

func rpcSetMCPEnabled(enabled bool) error {
	ensureConfigLoaded()
	apiAccessMu.Lock()
	defer apiAccessMu.Unlock()

	if !config.APIAccess.Enabled {
		return apiDisabledError()
	}
	previous := config.APIAccess.MCPDisabled
	if previous == !enabled {
		return nil
	}
	config.APIAccess.MCPDisabled = !enabled
	if err := apiSaveConfig(); err != nil {
		config.APIAccess.MCPDisabled = previous
		return fmt.Errorf("failed to save MCP access state: %w", err)
	}
	if !enabled {
		mcpGeneration++
	}
	apiLogger.Info().Bool("enabled", enabled).Msg("MCP access changed")
	announceAPIAccessStateLocked()
	return nil
}

func rpcCreateAPIToken(name string, role string, client string, expiresInDays int) (*APITokenCreated, error) {
	ensureConfigLoaded()
	name = strings.TrimSpace(name)
	if name == "" || len(name) > apiTokenNameMaxLength {
		return nil, fmt.Errorf("the token name must have 1 to %d characters", apiTokenNameMaxLength)
	}
	if apiRoleRank[APIRole(role)] == 0 {
		return nil, fmt.Errorf("unknown role: %s", role)
	}
	if len(client) > apiTokenNameMaxLength {
		return nil, errors.New("the client name is too long")
	}
	if expiresInDays < 0 || expiresInDays > apiTokenMaxExpiryDays {
		return nil, fmt.Errorf("expiresInDays must be 0 to %d", apiTokenMaxExpiryDays)
	}

	id, err := randomHex(8)
	if err != nil {
		return nil, err
	}
	secret, err := randomHex(24)
	if err != nil {
		return nil, err
	}
	secret = apiTokenPrefix + secret

	now := apiNow().UTC()
	token := APIToken{
		ID:     id,
		Name:   name,
		Role:   APIRole(role),
		Client: client,
		Hash:   hashAPIToken(secret),
	}
	if expiresInDays > 0 {
		expires := now.Add(time.Duration(expiresInDays) * 24 * time.Hour)
		token.ExpiresAt = &expires
	}

	apiAccessMu.Lock()
	defer apiAccessMu.Unlock()
	if err := replaceAPITokens(func(tokens []APIToken) []APIToken { return append(tokens, token) }); err != nil {
		return nil, err
	}
	apiLogger.Info().Str("token", name).Str("role", role).Msg("API token created")
	return &APITokenCreated{ID: id, Token: secret}, nil
}

func rpcRevokeAPIToken(id string) error {
	ensureConfigLoaded()
	apiAccessMu.Lock()
	defer apiAccessMu.Unlock()

	found := false
	err := replaceAPITokens(func(tokens []APIToken) []APIToken {
		kept := tokens[:0]
		for _, token := range tokens {
			if token.ID == id {
				found = true
				apiLogger.Info().Str("token", token.Name).Msg("API token revoked")
				continue
			}
			kept = append(kept, token)
		}
		return kept
	})
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("unknown token: %s", id)
	}
	delete(apiLastUsed, id)
	return nil
}

func authenticateAPIToken(authorization string, viaMCP bool) (*APIToken, *apiError) {
	ensureConfigLoaded()
	apiAccessMu.Lock()
	defer apiAccessMu.Unlock()

	if !config.APIAccess.Enabled {
		return nil, apiDisabledError()
	}

	scheme, secret, ok := strings.Cut(authorization, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || strings.TrimSpace(secret) == "" {
		return nil, &apiError{Status: http.StatusUnauthorized, Code: apiErrUnauthorized, Message: "Send the token in the header: Authorization: Bearer <token>"}
	}

	hash := []byte(hashAPIToken(strings.TrimSpace(secret)))
	var match *APIToken
	for i := range config.APIAccess.Tokens {
		if subtle.ConstantTimeCompare(hash, []byte(config.APIAccess.Tokens[i].Hash)) == 1 {
			token := config.APIAccess.Tokens[i]
			match = &token
		}
	}
	if match == nil {
		return nil, apiRevokedError()
	}

	now := apiNow()
	if apiErr := apiExpiredError(match, now); apiErr != nil {
		return nil, apiErr
	}

	// Tokens issued by "Connect an agent" can also call the HTTP API.
	// Only explicit script tokens on non-MCP routes survive a pause.
	if viaMCP || match.Client != "api" {
		if config.APIAccess.MCPDisabled {
			return nil, mcpDisabledError()
		}
		match.mcpGeneration = mcpGeneration
	}

	apiLastUsed[match.ID] = now
	if match.LastUsedAt == nil || now.Sub(*match.LastUsedAt) >= apiLastUsedSaveInterval {
		used := now.UTC()
		if err := replaceAPITokens(func(tokens []APIToken) []APIToken {
			for i := range tokens {
				if tokens[i].ID == match.ID {
					tokens[i].LastUsedAt = &used
				}
			}
			return tokens
		}); err != nil {
			apiLogger.Warn().Err(err).Msg("failed to save the last use of an API token")
		}
	}
	return match, nil
}

func apiDisabledError() *apiError {
	return &apiError{Status: http.StatusForbidden, Code: apiErrDisabled, Message: "API access is off. A person must turn it on in the JetKVM settings."}
}

func mcpDisabledError() *apiError {
	return &apiError{Status: http.StatusForbidden, Code: apiErrDisabled, Message: "MCP access was paused. A person can turn it back on in the JetKVM toolbar."}
}

func apiRevokedError() *apiError {
	return &apiError{Status: http.StatusUnauthorized, Code: apiErrUnauthorized, Message: "The token is not valid. It was revoked or it never existed."}
}

func apiExpiredError(token *APIToken, now time.Time) *apiError {
	if token.ExpiresAt == nil || now.Before(*token.ExpiresAt) {
		return nil
	}
	return &apiError{Status: http.StatusUnauthorized, Code: apiErrUnauthorized, Message: fmt.Sprintf("The token %q expired on %s. A person must create a new token in the JetKVM settings.", token.Name, token.ExpiresAt.UTC().Format(time.DateOnly))}
}

func apiAccessError(token *APIToken) *apiError {
	apiAccessMu.Lock()
	defer apiAccessMu.Unlock()
	if !config.APIAccess.Enabled {
		return apiDisabledError()
	}
	if token.mcpGeneration != 0 && (config.APIAccess.MCPDisabled || token.mcpGeneration != mcpGeneration) {
		return mcpDisabledError()
	}
	index := slices.IndexFunc(config.APIAccess.Tokens, func(t APIToken) bool { return t.ID == token.ID })
	if index < 0 {
		return apiRevokedError()
	}
	return apiExpiredError(&config.APIAccess.Tokens[index], apiNow())
}

func apiPersonControlError() *apiError {
	if !personHasControl() {
		return nil
	}
	return &apiError{Status: http.StatusConflict, Code: apiErrHumanInput, Message: "A person has control of the keyboard and mouse. Wait and try again. Calls work again after that person selects Resume."}
}

func apiInputError(token *APIToken) *apiError {
	if apiErr := apiAccessError(token); apiErr != nil {
		return apiErr
	}
	if apiErr := apiPersonControlError(); apiErr != nil {
		return apiErr
	}
	if last := lastHumanInput.Load(); last != nil && apiNow().Sub(*last) < apiHumanInputHold {
		return &apiError{Status: http.StatusConflict, Code: apiErrHumanInput, Message: "A person is using the keyboard or mouse. Wait 5 seconds and try again."}
	}
	return nil
}

func executeTokenKeyboardMacro(token *APIToken, macro []hidrpc.KeyboardMacroStep) error {
	run := tryRegisterKeyboardMacro()
	if run == nil {
		return &apiError{Status: http.StatusConflict, Code: apiErrHumanInput, Message: "The keyboard is in use. Wait a few seconds and try again."}
	}
	run.allowed = func() error {
		if apiErr := apiInputError(token); apiErr != nil {
			return apiErr
		}
		return nil
	}
	return run.execute(nil, macro)
}

func callAPIMethod(token *APIToken, method string, params map[string]any) (any, *apiError) {
	handler, ok := rpcHandlers[method]
	if !ok {
		return nil, &apiError{Status: http.StatusOK, Code: -32601, Message: "Method not found"}
	}
	if need := handler.role(); !token.Role.allows(need) {
		if need == APIRoleWebUI {
			return nil, &apiError{Status: http.StatusForbidden, Code: apiErrForbidden, Message: fmt.Sprintf("The method %s works only in the JetKVM web UI.", method)}
		}
		return nil, &apiError{Status: http.StatusForbidden, Code: apiErrForbidden, Message: fmt.Sprintf("The method %s needs the %s role. The token %q has the %s role.", method, need, token.Name, token.Role)}
	}
	if handler.Input {
		if apiErr := apiInputError(token); apiErr != nil {
			return nil, apiErr
		}
	}

	scopedLogger := apiLogger.With().Str("token", token.Name).Str("method", method).Logger()
	result, err := callRPCHandler(scopedLogger, handler, params, nil, token)
	if err != nil {
		scopedLogger.Warn().Err(err).Msg("API call failed")
		var apiErr *apiError
		if errors.As(err, &apiErr) {
			return nil, apiErr
		}
		return nil, &apiError{Status: http.StatusOK, Code: -32603, Message: "Internal error", Data: err.Error()}
	}
	scopedLogger.Debug().Msg("API call")
	if handler.Input {
		action, pointer, click := apiInputActivity(method, params)
		reportAPIActivity(token, action, pointer, click)
	}
	return result, nil
}
