package handler

import (
	"errors"
	"mime"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/lifei6671/plaindoc/apps/server/internal/server/response"
	"github.com/lifei6671/plaindoc/apps/server/internal/service"
)

type documentAPIKeyHandler struct {
	keys *service.DocumentAPIKeyService
}

type createDocumentAPIKeyRequest struct {
	Name   string                        `json:"name"`
	Scopes []service.DocumentAPIKeyScope `json:"scopes"`
}

type listDocumentAPIKeysResponse struct {
	Items []service.DocumentAPIKeySummary `json:"items"`
}

func NewDocumentAPIKeyHandler(keys *service.DocumentAPIKeyService) *documentAPIKeyHandler {
	return &documentAPIKeyHandler{keys: keys}
}

func (h *documentAPIKeyHandler) List(c *gin.Context) {
	accessToken, ok := documentAPIKeyAccessToken(c)
	if !ok {
		return
	}
	keys, err := h.keys.List(c.Request.Context(), accessToken)
	if err != nil {
		writeDocumentAPIKeyManagementError(c, err)
		return
	}
	response.JSON(c, http.StatusOK, listDocumentAPIKeysResponse{Items: keys})
}

func (h *documentAPIKeyHandler) Create(c *gin.Context) {
	accessToken, ok := documentAPIKeyAccessToken(c)
	if !ok {
		return
	}
	mediaType, _, err := mime.ParseMediaType(c.GetHeader("Content-Type"))
	if err != nil || mediaType != "application/json" {
		response.ErrorWithStatus(c, http.StatusBadRequest, response.CodeInvalidRequest, "请求须使用 application/json")
		return
	}
	var req createDocumentAPIKeyRequest
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4<<10)
	if err := c.ShouldBindJSON(&req); err != nil {
		response.AuthErrRequestBody.WriteWithStatus(c)
		return
	}
	key, err := h.keys.Create(c.Request.Context(), accessToken, req.Name, req.Scopes)
	if err != nil {
		writeDocumentAPIKeyManagementError(c, err)
		return
	}
	response.JSON(c, http.StatusOK, key)
}

func (h *documentAPIKeyHandler) Revoke(c *gin.Context) {
	accessToken, ok := documentAPIKeyAccessToken(c)
	if !ok {
		return
	}
	id := c.Param("keyId")
	if err := h.keys.Revoke(c.Request.Context(), accessToken, id); err != nil {
		writeDocumentAPIKeyManagementError(c, err)
		return
	}
	response.JSON(c, http.StatusOK, struct {
		ID string `json:"id"`
	}{ID: id})
}

func documentAPIKeyAccessToken(c *gin.Context) (string, bool) {
	c.Header("Cache-Control", "no-store")
	token, ok := bearerTokenFromRequest(c)
	if !ok {
		response.AuthErrAccessToken.Write(c)
	}
	return token, ok
}

func writeDocumentAPIKeyManagementError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrUnauthorized):
		// Preserve the dashboard's existing token refresh behavior for stale sessions.
		response.AuthErrAccessToken.Write(c)
	case errors.Is(err, service.ErrLoginIPDenied):
		response.AuthErrLoginIPDenied.WriteWithStatus(c)
	case errors.Is(err, service.ErrDocumentAPIKeyName):
		response.DocumentAPIKeyErrName.WriteWithStatus(c)
	case errors.Is(err, service.ErrDocumentAPIKeyScopes):
		response.DocumentAPIKeyErrScopes.WriteWithStatus(c)
	case errors.Is(err, service.ErrDocumentAPIKeyNotFound):
		response.DocumentAPIKeyErrNotFound.WriteWithStatus(c)
	default:
		response.FromError(c, err)
	}
}
