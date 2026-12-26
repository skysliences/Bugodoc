package handler

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/lifei6671/plaindoc/apps/server/internal/server/response"
	"github.com/lifei6671/plaindoc/apps/server/internal/service"
)

func writeDocumentExportForbidden(c *gin.Context) {
	response.Error(c, http.StatusForbidden, response.CodeForbidden, "你没有权限导出该文档")
}

func (h *readerPageHandler) CheckDocumentExportAccess(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	spaceID := strings.TrimSpace(c.Param("spaceId"))
	documentID := strings.TrimSpace(c.Param("docId"))
	viewer := h.resolveOptionalViewerIdentity(c)
	authorizedDocumentID, allowed, err := h.readerPageService.ResolveDocumentExportAccess(c.Request.Context(), spaceID, documentID, viewer.UserID)
	switch {
	case errors.Is(err, service.ErrSpaceNotFound), errors.Is(err, service.ErrDocumentNotFound):
		response.Error(c, http.StatusNotFound, response.CodeDocumentNotFound, "文档不存在，或已被删除")
	case errors.Is(err, service.ErrViewerLoginRequired), errors.Is(err, service.ErrSpaceAccessDenied), errors.Is(err, service.ErrDocumentAccessDenied):
		writeDocumentExportForbidden(c)
	case err != nil:
		setRequestErrmsg(c, err, "校验文档导出权限失败")
		response.InternalError(c)
	case !allowed:
		writeDocumentExportForbidden(c)
	default:
		if _, err := h.authorizeDocumentPassword(c, authorizedDocumentID, viewer.UserID); err != nil {
			writeReaderDocumentPasswordError(c, err)
			return
		}
		h.writeDocumentExportAccess(c, spaceID, authorizedDocumentID, viewer.UserID)
	}
}

func (h *documentSharePageHandler) CheckDocumentExportAccess(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	spaceID := strings.TrimSpace(c.Param("spaceId"))
	viewer := h.readerRenderer.resolveOptionalViewerIdentity(c)
	share, _, err := h.authorizeShareContent(c, spaceID, strings.TrimSpace(c.Param("docKey")), viewer.UserID)
	if err != nil {
		if !writeMappedDocumentShareError(c, err) {
			response.InternalError(c)
		}
		return
	}
	allowed, err := h.documentShareService.DocumentExportAllowed(c.Request.Context(), share.DocumentID, viewer.UserID)
	if err != nil {
		setRequestErrmsg(c, err, "校验分享文档导出权限失败")
		response.InternalError(c)
		return
	}
	if !allowed {
		writeDocumentExportForbidden(c)
		return
	}
	h.readerRenderer.writeDocumentExportAccess(c, spaceID, share.DocumentID, viewer.UserID)
}

func (h *readerPageHandler) writeDocumentExportAccess(c *gin.Context, spaceID, documentID, viewerID string) {
	var data struct {
		ContentMD *string `json:"contentMd,omitempty"`
	}
	if c.Request.Method == http.MethodPost {
		if c.Query("format") == "markdown" {
			expectedVersion := 0
			if rawVersion, present := c.GetQuery("contentVersion"); present {
				version, err := strconv.Atoi(rawVersion)
				if err != nil || version <= 0 {
					response.ErrorWithStatus(c, http.StatusBadRequest, response.CodeInvalidRequest, "文档版本参数无效")
					return
				}
				expectedVersion = version
			}
			content, err := h.readerPageService.ReadAuthorizedMarkdownExport(c.Request.Context(), spaceID, documentID, expectedVersion)
			if errors.Is(err, service.ErrDocumentNotFound) {
				response.ErrorWithStatus(c, http.StatusNotFound, response.CodeDocumentNotFound, "文档不存在，或无法导出 Markdown")
				return
			}
			if errors.Is(err, service.ErrReaderDocumentVersionChanged) {
				response.ErrorWithStatus(c, http.StatusConflict, response.CodeDocumentVersionConflict, "文档已更新，请刷新页面后重新导出。")
				return
			}
			if err != nil {
				setRequestErrmsg(c, err, "读取 Markdown 导出正文失败")
				response.InternalError(c)
				return
			}
			data.ContentMD = &content
		}
		recordDocumentActivity(c, h.activityRepo, viewerID, documentID, "download")
	}
	response.JSON(c, http.StatusOK, data)
}
