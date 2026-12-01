package handler

import (
	"errors"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/lifei6671/plaindoc/apps/server/internal/server/response"
	"github.com/lifei6671/plaindoc/apps/server/internal/storage/models"
	"github.com/lifei6671/plaindoc/apps/server/internal/storage/repository"
	"gorm.io/gorm"
)

func (h *documentAPIHandler) ListRevisions(c *gin.Context) {
	page, err := parseWorkspaceRevisionPositiveQueryInt(c.Query("page"), defaultWorkspaceRevisionPage)
	if err != nil {
		response.Error(c, http.StatusBadRequest, response.CodeInvalidPage, "page 参数不合法")
		return
	}
	pageSize, err := parseWorkspaceRevisionPositiveQueryInt(c.Query("pageSize"), defaultWorkspaceRevisionPageSize)
	if err != nil || pageSize > maxWorkspaceRevisionPageSize || page >= math.MaxInt/pageSize {
		response.Error(c, http.StatusBadRequest, response.CodeInvalidPageSize, "pageSize 必须在 1 到 100 之间，且组合分页参数不能溢出")
		return
	}
	rows, err := h.workspace.workspaceRepo.ListRevisionSummariesByDocumentID(c.Request.Context(), repository.WorkspaceListRevisionSummariesParams{
		DocumentID: c.Param("docId"), Limit: pageSize, Offset: (page - 1) * pageSize,
	})
	if err != nil {
		response.InternalError(c)
		return
	}
	items := make([]workspaceRevisionSummaryResponse, 0, len(rows))
	for _, row := range rows {
		items = append(items, workspaceRevisionSummaryResponseFromRecord(row))
	}
	response.JSON(c, http.StatusOK, struct {
		Items    []workspaceRevisionSummaryResponse `json:"items"`
		Page     int                                `json:"page"`
		PageSize int                                `json:"pageSize"`
	}{Items: items, Page: page, PageSize: pageSize})
}

func (h *documentAPIHandler) GetRevision(c *gin.Context) {
	includeContent := false
	if raw, present := c.GetQuery("includeContent"); present {
		var err error
		includeContent, err = strconv.ParseBool(raw)
		if err != nil {
			response.Error(c, http.StatusBadRequest, response.CodeInvalidRequest, "includeContent 必须为布尔值")
			return
		}
	}
	record := h.getDocumentAPIRevision(c)
	if record == nil {
		return
	}
	detail := workspaceRevisionDetailResponseFromRecord(*record)
	if detail.File != nil {
		detail.File.BlobID = ""
	}
	if !includeContent {
		detail.ContentMD = nil
	}
	if detail.ContentMD != nil {
		allowed, err := h.workspace.visibilityService.DocumentCopyAllowed(c.Request.Context(), c.Param("docId"), documentAPIActorID(c))
		if err != nil {
			writeWorkspaceDocumentAccessError(c, err)
			return
		}
		if !allowed {
			response.WorkspaceErrInsufficientDocumentPermission.Write(c)
			return
		}
	}
	response.JSON(c, http.StatusOK, detail)
}

func (h *documentAPIHandler) RestoreTextRevision(c *gin.Context) {
	id, actorID := c.Param("docId"), documentAPIActorID(c)
	if !h.workspace.requireDocumentWrite(c, id, actorID) {
		return
	}
	var req struct {
		BaseVersion int `json:"baseVersion"`
	}
	if !readDocumentAPIJSON(c, &req) {
		return
	}
	if req.BaseVersion <= 0 {
		response.WorkspaceErrBaseversionRequired.Write(c)
		return
	}
	generation, err := h.authorizeDocumentPassword(c, id, actorID, c.GetHeader("X-Document-Password"))
	if err != nil {
		writeDocumentPasswordError(c, err)
		return
	}
	revision := h.getDocumentAPIRevision(c)
	if revision == nil {
		return
	}
	if revision.ContentMD == nil || revision.Format != models.DocumentFormatMarkdown {
		response.WorkspaceErrDocumentFormatInvalid.Write(c)
		return
	}
	result, conflict := h.workspace.saveMarkdownDocument(c, actorID, id, saveWorkspaceDocumentRequest{
		ContentMD: *revision.ContentMD, BaseVersion: req.BaseVersion,
	}, &generation)
	if result == nil {
		return
	}
	if conflict {
		writeDocumentAPIVersionConflict(c, "currentVersion", result.Version)
		return
	}
	writeDocumentAPITextResult(c, result)
}

func (h *documentAPIHandler) RestoreSourceRevision(c *gin.Context) {
	input, ok := h.requireSourceWrite(c)
	if !ok {
		return
	}
	var req struct {
		BaseContentVersion int `json:"baseContentVersion"`
	}
	if !readDocumentAPIJSON(c, &req) {
		return
	}
	if req.BaseContentVersion <= 0 {
		response.Error(c, http.StatusBadRequest, response.CodeInvalidRequest, "baseContentVersion 必须是正整数")
		return
	}
	if !checkDocumentAPISourceVersion(c, input.current, req.BaseContentVersion) {
		return
	}
	target := h.getDocumentAPIRevision(c)
	if target == nil {
		return
	}
	if target.BlobID == nil || target.FileName == nil {
		response.WorkspaceErrDocumentFormatInvalid.Write(c)
		return
	}
	ctx := c.Request.Context()
	blob, err := h.workspace.documentAttachmentRepo.GetBlobByBlobID(ctx, *target.BlobID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			response.WorkspaceErrDocumentNotFound.Write(c)
		} else {
			response.InternalError(c)
		}
		return
	}

	var attachment *models.DocumentAttachment
	var content []byte
	if models.IsOfficeDocumentFormat(input.current.Format) {
		if target.Format != input.current.Format {
			response.WorkspaceErrDocumentFormatInvalid.Write(c)
			return
		}
		content, err = h.workspace.readOfficeRevisionRestoreSourceContent(ctx, blob.BlobID)
		if err != nil {
			setRequestErrmsg(c, err, "读取源文件修订失败")
			response.InternalError(c)
			return
		}
	} else {
		attachment, err = h.getDocumentAPIImportedAttachment(c, input.current)
		if err != nil {
			writeWorkspaceDocumentAccessError(c, err)
			return
		}
		if models.IsImportedImageObjectKey(attachment.ObjectKey) != models.IsImportedImageObjectKey(blob.ObjectKey) ||
			models.IsImportedOriginalObjectKey(attachment.ObjectKey) != models.IsImportedOriginalObjectKey(blob.ObjectKey) {
			response.WorkspaceErrDocumentFormatInvalid.Write(c)
			return
		}
	}
	h.saveDocumentAPISource(c, input, blob, *target.FileName, content, attachment, false, time.Now().UTC())
}

func (h *documentAPIHandler) getDocumentAPIRevision(c *gin.Context) *repository.WorkspaceRevisionDetailRecord {
	record, err := h.workspace.workspaceRepo.GetRevisionDetailByID(c.Request.Context(), c.Param("docId"), c.Param("revisionId"))
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			response.WorkspaceErrDocumentNotFound.Write(c)
		} else {
			response.InternalError(c)
		}
		return nil
	}
	return record
}
