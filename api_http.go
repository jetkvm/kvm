package kvm

import (
	"encoding/json"
	"net/http"

	"github.com/gin-gonic/gin"
)

const apiMaxBodyBytes = 1 << 20

func writeAPIError(c *gin.Context, id any, e *apiError) {
	body := gin.H{"code": e.Code, "message": e.Message}
	if e.Data != "" {
		body["data"] = e.Data
	}
	if e.Status == http.StatusUnauthorized {
		c.Header("WWW-Authenticate", "Bearer")
	}
	c.AbortWithStatusJSON(e.Status, gin.H{"jsonrpc": "2.0", "id": id, "error": body})
}

func handleAPIRPC(c *gin.Context) {
	var request JSONRPCRequest
	body := http.MaxBytesReader(c.Writer, c.Request.Body, apiMaxBodyBytes)
	decodeErr := json.NewDecoder(body).Decode(&request)

	token, apiErr := authenticateAPIToken(c.GetHeader("Authorization"), false)
	if apiErr != nil {
		writeAPIError(c, nil, apiErr)
		return
	}
	if decodeErr != nil || request.Method == "" {
		writeAPIError(c, nil, &apiError{Status: http.StatusBadRequest, Code: -32700, Message: "Send one JSON-RPC 2.0 request object with a method."})
		return
	}

	result, apiErr := callAPIMethod(token, request.Method, request.Params)
	if denied := apiAccessError(token); denied != nil {
		writeAPIError(c, request.ID, denied)
		return
	}
	if apiErr != nil {
		writeAPIError(c, request.ID, apiErr)
		return
	}
	c.JSON(http.StatusOK, gin.H{"jsonrpc": "2.0", "id": request.ID, "result": result})
}
