package handler

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/lifei6671/plaindoc/apps/server/internal/server/response"
	"github.com/lifei6671/plaindoc/apps/server/internal/service"
	"github.com/lifei6671/plaindoc/apps/server/internal/storage/models"
)

const maxDocumentAPIJSONBytes = 8 << 20
const documentAPIActorKey = "document_api_actor_id"

type documentAPIHandler struct {
	workspace  *workspaceHandler
	keys       *service.DocumentAPIKeyService
	reader     *service.ReaderPageService
	homeSearch *service.HomeSearchService
}

func NewDocumentAPIHandler(workspace *workspaceHandler, keys *service.DocumentAPIKeyService) *documentAPIHandler {
	return &documentAPIHandler{workspace: workspace, keys: keys}
}

// RequireScope binds an API key actor to this request only on explicitly scoped routes.
func (h *documentAPIHandler) RequireScope(scope service.DocumentAPIKeyScope) gin.HandlerFunc {
	return func(c *gin.Context) {
		actorID, ok := h.authorize(c, scope)
		if !ok {
			c.Abort()
			return
		}
		c.Set(documentAPIActorKey, actorID)
		c.Next()
	}
}

func documentAPIActorID(c *gin.Context) string {
	return c.GetString(documentAPIActorKey)
}

func (h *documentAPIHandler) RequireUnlocked(c *gin.Context) {
	documentID := c.Param("docId")
	actorID := documentAPIActorID(c)
	if actorID == "" {
		response.WorkspaceErrAccessToken.Write(c)
		return
	}
	if err := h.workspace.documentPasswords.AuthorizeRead(c.Request.Context(), documentID, actorID); err != nil {
		writeWorkspaceDocumentAccessError(c, err)
		return
	}
	if !h.requireAPIDocumentPassword(c, documentID, actorID) {
		return
	}
	c.Next()
}

func (h *documentAPIHandler) requireAPIDocumentPassword(c *gin.Context, documentID, actorID string) bool {
	if _, err := h.authorizeDocumentPassword(c, documentID, actorID, c.GetHeader("X-Document-Password")); err != nil {
		writeDocumentPasswordError(c, err)
		return false
	}
	return true
}

func (h *documentAPIHandler) Create(c *gin.Context) {
	actorID, ok := h.authorize(c, service.DocumentAPIKeyScopeCreate)
	if !ok {
		return
	}
	spaceID, spaceAccess := h.workspace.requireNodeCreateAccess(c, actorID)
	if spaceAccess == nil {
		return
	}

	var req struct {
		Title              string                 `json:"title"`
		ParentID           *string                `json:"parentId"`
		DocumentIdentifier *string                `json:"documentIdentifier"`
		TemplateID         *string                `json:"templateId"`
		ContentMD          *string                `json:"contentMd"`
		Format             *models.DocumentFormat `json:"format"`
	}
	if !readDocumentAPIJSON(c, &req) {
		return
	}
	title := strings.TrimSpace(req.Title)
	if title == "" || utf8.RuneCountInString(title) > 255 || strings.ContainsRune(title, '\x00') || strings.ContainsRune(derefOptionalString(req.ContentMD), '\x00') {
		response.WorkspaceErrCreateNodeRequest.Write(c)
		return
	}
	if req.Format != nil && *req.Format != models.DocumentFormatMarkdown {
		if (*req.Format != models.DocumentFormatDOCX && *req.Format != models.DocumentFormatXLSX) || req.ContentMD != nil || req.TemplateID != nil {
			response.WorkspaceErrDocumentFormatInvalid.Write(c)
			return
		}
		if _, ok := h.authorize(c, service.DocumentAPIKeyScopeFiles); !ok {
			return
		}
	}
	created := h.workspace.createNode(c, actorID, spaceID, spaceAccess, createWorkspaceNodeRequest{
		ParentID:           req.ParentID,
		Type:               models.NodeTypeDoc,
		Title:              title,
		DocumentIdentifier: req.DocumentIdentifier,
		TemplateID:         req.TemplateID,
		initialContent:     req.ContentMD,
		Format:             req.Format,
	})
	if created == nil {
		return
	}
	if req.ContentMD != nil {
		h.workspace.syncDocumentImageAssets(c, created.DocID, spaceID, *req.ContentMD, time.Now().UTC())
	}
	response.JSONWithStatus(c, http.StatusCreated, struct {
		NodeID  string `json:"nodeId"`
		DocID   string `json:"docId"`
		Version int    `json:"version"`
	}{NodeID: created.NodeID, DocID: created.DocID, Version: 1})
}

func (h *documentAPIHandler) Update(c *gin.Context) {
	h.writeContent(c, false)
}

func (h *documentAPIHandler) Append(c *gin.Context) {
	h.writeContent(c, true)
}

func (h *documentAPIHandler) UpdateIdentifier(c *gin.Context) {
	documentID, actorID := c.Param("docId"), documentAPIActorID(c)
	if err := h.workspace.visibilityService.AuthorizeDocumentFileWrite(c.Request.Context(), documentID, actorID); err != nil {
		writeWorkspaceDocumentAccessError(c, err)
		return
	}
	if !h.requireAPIDocumentPassword(c, documentID, actorID) {
		return
	}
	var req struct {
		Identifier json.RawMessage `json:"identifier"`
	}
	if !readDocumentAPIJSON(c, &req) {
		return
	}
	var identifier *string
	if len(req.Identifier) == 0 || json.Unmarshal(req.Identifier, &identifier) != nil {
		response.WorkspaceErrDocumentIdentifierInvalid.Write(c)
		return
	}
	h.workspace.updateDocumentIdentifier(c, actorID, documentID, identifier)
}

func (h *documentAPIHandler) writeContent(c *gin.Context, appendContent bool) {
	actorID, ok := h.authorize(c, service.DocumentAPIKeyScopeUpdate)
	if !ok {
		return
	}
	documentID := strings.TrimSpace(c.Param("docId"))
	if documentID == "" {
		response.WorkspaceErrDocumentIDRequired.Write(c)
		return
	}
	if !h.workspace.requireDocumentWrite(c, documentID, actorID) {
		return
	}

	var req struct {
		ContentMD        *string `json:"contentMd"`
		BaseVersion      int     `json:"baseVersion"`
		DocumentPassword string  `json:"documentPassword"`
	}
	if !readDocumentAPIJSON(c, &req) {
		return
	}
	if req.ContentMD == nil || strings.ContainsRune(*req.ContentMD, '\x00') {
		response.WorkspaceErrSaveDocumentRequest.Write(c)
		return
	}
	if appendContent && *req.ContentMD == "" {
		response.Error(c, http.StatusBadRequest, response.CodeInvalidRequest, "追加内容不能为空")
		return
	}
	if req.BaseVersion <= 0 {
		response.WorkspaceErrBaseversionRequired.Write(c)
		return
	}
	password := req.DocumentPassword
	if password == "" {
		password = c.GetHeader("X-Document-Password")
	}
	passwordGeneration, err := h.authorizeDocumentPassword(c, documentID, actorID, password)
	if err != nil {
		writeDocumentPasswordError(c, err)
		return
	}
	result, conflict := h.workspace.saveMarkdownDocument(c, actorID, documentID, saveWorkspaceDocumentRequest{
		ContentMD:     *req.ContentMD,
		BaseVersion:   req.BaseVersion,
		appendContent: appendContent,
	}, &passwordGeneration)
	if result == nil {
		return
	}
	if conflict {
		writeDocumentAPIVersionConflict(c, "currentVersion", result.Version)
		return
	}
	writeDocumentAPITextResult(c, result)
}

func writeDocumentAPITextResult(c *gin.Context, result *workspaceDocumentRow) {
	response.JSON(c, http.StatusOK, struct {
		DocID     string `json:"docId"`
		Version   int    `json:"version"`
		UpdatedAt string `json:"updatedAt"`
	}{DocID: result.DocumentID, Version: result.Version, UpdatedAt: formatWorkspaceTime(result.UpdatedAtRaw)})
}

func writeDocumentAPIVersionConflict(c *gin.Context, versionField string, version int) {
	c.JSON(http.StatusConflict, response.JsonResult[map[string]int]{
		Code:      response.ResolveErrorCode(response.CodeDocumentVersionConflict),
		Message:   "文档版本已更新",
		RequestID: response.RequestIDFromContext(c),
		Data:      map[string]int{versionField: version},
	})
}

func (h *documentAPIHandler) authorize(c *gin.Context, scope service.DocumentAPIKeyScope) (string, bool) {
	c.Header("Cache-Control", "no-store")
	token, _ := bearerTokenFromHeader(c)
	actorID, err := h.keys.Authorize(c.Request.Context(), token, scope)
	switch {
	case err == nil:
		return actorID, true
	case errors.Is(err, service.ErrDocumentAPIKeyInvalid):
		c.Header("WWW-Authenticate", "Bearer")
		response.Error(c, http.StatusUnauthorized, response.CodeUnauthorized, "API 密钥无效")
	case errors.Is(err, service.ErrDocumentAPIKeyScopeDenied):
		response.Error(c, http.StatusForbidden, response.CodeForbidden, "API 密钥缺少此操作的权限")
	case errors.Is(err, service.ErrLoginIPDenied):
		response.Error(c, http.StatusForbidden, response.CodeForbidden, "当前 IP 未获授权")
	default:
		response.InternalError(c)
	}
	return "", false
}

func (h *documentAPIHandler) authorizeDocumentPassword(c *gin.Context, documentID, actorID, password string) (string, error) {
	ctx := c.Request.Context()
	passwords := h.workspace.documentPasswords
	generation, err := passwords.Generation(ctx, documentID)
	if err != nil || generation == "" {
		return generation, err
	}
	if err := passwords.AuthorizeRead(ctx, documentID, actorID); err != nil {
		return "", err
	}
	if password == "" {
		return "", service.ErrDocumentPasswordRequired
	}
	grant, err := passwords.Unlock(ctx, documentID, actorID, password, c.ClientIP())
	if err != nil {
		return "", err
	}
	return passwords.AuthorizedGeneration(ctx, documentID, actorID, grant)
}

func readDocumentAPIJSON(c *gin.Context, target any) bool {
	mediaType, _, err := mime.ParseMediaType(c.GetHeader("Content-Type"))
	if err != nil || mediaType != "application/json" {
		response.Error(c, http.StatusUnsupportedMediaType, response.CodeInvalidRequest, "请求须使用 application/json")
		return false
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxDocumentAPIJSONBytes)
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	err = decoder.Decode(target)
	if err == nil {
		err = decoder.Decode(new(json.RawMessage))
		if err == io.EOF {
			return true
		}
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		response.Error(c, http.StatusRequestEntityTooLarge, response.CodeInvalidRequest, "请求正文超过 8 MiB")
	} else {
		response.Error(c, http.StatusBadRequest, response.CodeInvalidRequest, "请求必须包含有效的 JSON 对象")
	}
	return false
}
