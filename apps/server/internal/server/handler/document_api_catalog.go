package handler

import (
	"errors"
	"math"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/lifei6671/plaindoc/apps/server/internal/server/response"
	"github.com/lifei6671/plaindoc/apps/server/internal/service"
	"github.com/lifei6671/plaindoc/apps/server/internal/storage/models"
	"gorm.io/gorm"
)

const (
	defaultDocumentAPIPageSize = 20
	maxDocumentAPIPageSize     = 100
)

type documentAPIPagination struct {
	Page     int   `json:"page"`
	PageSize int   `json:"pageSize"`
	Total    int64 `json:"total"`
}

type documentAPISpace struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Visibility models.Visibility `json:"visibility"`
	UpdatedAt  string            `json:"updatedAt"`
}

type documentAPISearchHit struct {
	DocID     string `json:"docId"`
	SpaceID   string `json:"spaceId"`
	SpaceName string `json:"spaceName"`
	Title     string `json:"title"`
	RouteKey  string `json:"routeKey"`
	UpdatedAt string `json:"updatedAt"`
}

type documentAPIDetail struct {
	DocID              string                      `json:"docId"`
	NodeID             string                      `json:"nodeId"`
	SpaceID            string                      `json:"spaceId"`
	DocumentIdentifier *string                     `json:"documentIdentifier,omitempty"`
	Title              string                      `json:"title"`
	Format             *models.DocumentFormat      `json:"format,omitempty"`
	ImportedFileKind   models.ImportedFileKind     `json:"importedFileKind,omitempty"`
	Visibility         models.Visibility           `json:"visibility"`
	Version            int                         `json:"version"`
	ContentVersion     int                         `json:"contentVersion"`
	UpdatedAt          string                      `json:"updatedAt"`
	Locked             bool                        `json:"locked"`
	CanCopy            bool                        `json:"canCopy"`
	CanExport          bool                        `json:"canExport"`
	SourceFileName     string                      `json:"sourceFileName,omitempty"`
	SourceMimeType     string                      `json:"sourceMimeType,omitempty"`
	RenderStatus       models.DocumentRenderStatus `json:"renderStatus,omitempty"`
	ContentMD          *string                     `json:"contentMd,omitempty"`
	ContentHTML        *string                     `json:"contentHtml,omitempty"`
}

func (h *documentAPIHandler) SetCatalogServices(reader *service.ReaderPageService, search *service.HomeSearchService) {
	h.reader = reader
	h.homeSearch = search
}

func (h *documentAPIHandler) ListSpaces(c *gin.Context) {
	actorID, ok := h.authorize(c, service.DocumentAPIKeyScopeRead)
	if !ok {
		return
	}
	page, pageSize, ok := parseDocumentAPIPagination(c)
	if !ok {
		return
	}
	rows, total, err := h.workspace.visibilityService.ListReadableSpaces(c.Request.Context(), actorID, pageSize, (page-1)*pageSize)
	if err != nil {
		setRequestErrmsg(c, err, "读取 API 空间列表失败")
		response.InternalError(c)
		return
	}
	items := make([]documentAPISpace, 0, len(rows))
	for _, row := range rows {
		items = append(items, documentAPISpace{
			ID: row.Space.SpaceID, Name: row.Space.Name, Visibility: row.Space.Visibility,
			UpdatedAt: row.Space.UpdatedAt.UTC().Format(time.RFC3339Nano),
		})
	}
	response.JSON(c, http.StatusOK, struct {
		Items      []documentAPISpace    `json:"items"`
		Pagination documentAPIPagination `json:"pagination"`
	}{Items: items, Pagination: documentAPIPagination{Page: page, PageSize: pageSize, Total: total}})
}

func (h *documentAPIHandler) GetSpaceTree(c *gin.Context) {
	actorID, ok := h.authorize(c, service.DocumentAPIKeyScopeRead)
	if !ok {
		return
	}
	spaceID := strings.TrimSpace(c.Param("spaceId"))
	if spaceID == "" {
		response.WorkspaceErrSpaceIDRequired.Write(c)
		return
	}
	space, tree, err := h.reader.BuildDocumentCatalog(c.Request.Context(), spaceID, actorID)
	if err != nil {
		if !response.WriteMappedError(c, err, accessGetSpaceErrorMappings...) {
			setRequestErrmsg(c, err, "读取 API 空间目录失败")
			response.InternalError(c)
		}
		return
	}
	response.JSON(c, http.StatusOK, struct {
		Space service.ReaderSpaceViewModel      `json:"space"`
		Items []service.ReaderTreeNodeViewModel `json:"items"`
	}{Space: space, Items: tree})
}

func (h *documentAPIHandler) SearchDocuments(c *gin.Context) {
	actorID, ok := h.authorize(c, service.DocumentAPIKeyScopeRead)
	if !ok {
		return
	}
	keyword := strings.TrimSpace(c.Query("q"))
	if keyword == "" || utf8.RuneCountInString(keyword) > 200 {
		response.Error(c, http.StatusBadRequest, response.CodeInvalidRequest, "q 必须包含 1 至 200 个字符")
		return
	}
	page, pageSize, ok := parseDocumentAPIPagination(c)
	if !ok {
		return
	}
	result, err := h.homeSearch.Search(c.Request.Context(), service.HomeSearchInput{
		ViewerUserID: actorID, Keyword: keyword, Page: page, PageSize: pageSize,
	})
	if err != nil {
		setRequestErrmsg(c, err, "API 文档检索失败")
		response.InternalError(c)
		return
	}
	items := make([]documentAPISearchHit, 0, len(result.Items))
	for _, item := range result.Items {
		items = append(items, documentAPISearchHit{
			DocID: item.DocumentID, SpaceID: item.SpaceID, SpaceName: item.SpaceName, Title: item.Title,
			RouteKey: item.DocumentRouteKey, UpdatedAt: item.UpdatedAt.UTC().Format(time.RFC3339Nano),
		})
	}
	response.JSON(c, http.StatusOK, struct {
		Items      []documentAPISearchHit `json:"items"`
		Pagination documentAPIPagination  `json:"pagination"`
	}{Items: items, Pagination: documentAPIPagination{Page: result.Page, PageSize: result.PageSize, Total: result.Total}})
}

func parseDocumentAPIPagination(c *gin.Context) (int, int, bool) {
	page, pageErr := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, sizeErr := strconv.Atoi(c.DefaultQuery("pageSize", strconv.Itoa(defaultDocumentAPIPageSize)))
	if pageErr != nil || sizeErr != nil || page < 1 || pageSize < 1 || pageSize > maxDocumentAPIPageSize || page-1 > math.MaxInt/pageSize {
		response.Error(c, http.StatusBadRequest, response.CodeInvalidRequest, "分页参数无效，pageSize 必须在 1 至 100 之间")
		return 0, 0, false
	}
	return page, pageSize, true
}

func (h *documentAPIHandler) GetDocument(c *gin.Context) {
	actorID, ok := h.authorize(c, service.DocumentAPIKeyScopeRead)
	if !ok {
		return
	}
	includeContent, err := strconv.ParseBool(c.DefaultQuery("includeContent", "false"))
	if err != nil {
		response.Error(c, http.StatusBadRequest, response.CodeInvalidRequest, "includeContent 必须为布尔值")
		return
	}
	document, ok := h.readableDocument(c, actorID)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	documentID := document.DocumentID
	copyAllowed, err := h.workspace.visibilityService.DocumentCopyAllowed(ctx, documentID, actorID)
	if err != nil {
		writeWorkspaceDocumentAccessError(c, err)
		return
	}
	exportAllowed, err := h.workspace.visibilityService.DocumentExportAllowed(ctx, documentID, actorID)
	if err != nil {
		writeWorkspaceDocumentAccessError(c, err)
		return
	}
	var generation string
	if includeContent {
		if !copyAllowed {
			response.Error(c, http.StatusForbidden, response.CodeForbidden, "你没有权限复制该文档正文")
			return
		}
		generation, err = h.authorizeDocumentPassword(c, documentID, actorID, c.GetHeader("X-Document-Password"))
	} else {
		generation, err = h.workspace.documentPasswords.Generation(ctx, documentID)
	}
	if err != nil {
		writeDocumentPasswordError(c, err)
		return
	}
	row, err := h.workspace.workspaceRepo.GetDocumentIncludingImportedOriginal(ctx, documentID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		response.WorkspaceErrDocumentNotFound.Write(c)
		return
	}
	if err != nil {
		setRequestErrmsg(c, err, "读取 API 文档元数据失败")
		response.InternalError(c)
		return
	}
	format := models.NormalizeDocumentFormat(row.Format)
	result := documentAPIDetail{
		DocID: documentID, NodeID: row.NodeID, SpaceID: row.SpaceID, DocumentIdentifier: row.ReaderSlug,
		Title: row.Title, Format: &format, ImportedFileKind: row.ImportedFileKind, Visibility: document.Visibility,
		Version: row.Version, ContentVersion: normalizeAccessContentVersion(row.ContentVersion, row.Version),
		UpdatedAt: formatWorkspaceTime(row.UpdatedAtRaw), Locked: generation != "",
		CanCopy: copyAllowed, CanExport: exportAllowed,
		SourceFileName: derefOptionalString(row.SourceFileName), SourceMimeType: derefOptionalString(row.SourceMimeType),
	}
	if row.ImportedFileKind == models.ImportedFileKindImage || row.ImportedFileKind == models.ImportedFileKindUnsupported {
		result.Format = nil
		if row.ImportedFileKind == models.ImportedFileKindUnsupported {
			node, err := h.workspace.workspaceRepo.GetNodeByNodeID(ctx, row.NodeID)
			if errors.Is(err, gorm.ErrRecordNotFound) {
				response.WorkspaceErrDocumentNotFound.Write(c)
				return
			}
			if err != nil {
				setRequestErrmsg(c, err, "读取导入文件节点标题失败")
				response.InternalError(c)
				return
			}
			result.Title = node.Title
		}
		attachment, err := h.workspace.getImportedFileAttachment(ctx, documentID, row.ImportedFileKind)
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			setRequestErrmsg(c, err, "读取导入文件元数据失败")
			response.InternalError(c)
			return
		}
		if attachment != nil {
			result.SourceFileName, result.SourceMimeType = attachment.FileName, attachment.MimeType
		}
	}
	if models.IsOfficeDocumentFormat(format) {
		result.RenderStatus = models.NormalizeDocumentRenderStatus(row.RenderStatus)
	}
	if includeContent {
		switch {
		case result.Format != nil && format == models.DocumentFormatMarkdown:
			result.ContentMD = &row.ContentMD
		case result.RenderStatus == models.DocumentRenderStatusSuccess:
			result.ContentHTML = &row.ContentMD
		default:
			response.Error(c, http.StatusBadRequest, response.CodeInvalidOperation, "当前文档暂无可读取的文本正文")
			return
		}
		recordDocumentActivity(c, h.workspace.auditLogRepo, actorID, documentID, "read")
	}
	response.JSON(c, http.StatusOK, result)
}

func (h *documentAPIHandler) DownloadDocument(c *gin.Context) {
	actorID, ok := h.authorize(c, service.DocumentAPIKeyScopeExport)
	if !ok {
		return
	}
	document, ok := h.readableDocument(c, actorID)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	documentID := document.DocumentID
	allowed, err := h.workspace.visibilityService.DocumentExportAllowed(ctx, documentID, actorID)
	if err != nil {
		writeWorkspaceDocumentAccessError(c, err)
		return
	}
	if !allowed {
		writeDocumentExportForbidden(c)
		return
	}
	if _, err := h.authorizeDocumentPassword(c, documentID, actorID, c.GetHeader("X-Document-Password")); err != nil {
		writeDocumentPasswordError(c, err)
		return
	}

	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Access-Control-Expose-Headers", "Content-Disposition")
	switch {
	case document.ImportedFileKind == models.ImportedFileKindImage || document.ImportedFileKind == models.ImportedFileKindUnsupported:
		attachment, err := h.workspace.getImportedFileAttachment(ctx, documentID, document.ImportedFileKind)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			response.DocumentAttachmentErrAttachmentNotFound.Write(c)
			return
		}
		if err != nil {
			writeImportedOriginalDownloadError(c, err)
			return
		}
		if document.ImportedFileKind == models.ImportedFileKindUnsupported {
			attachment.MimeType = "application/octet-stream"
		}
		h.workspace.serveLocalDocumentAttachment(c, attachment, service.DocumentAttachmentLinkPurposeDownload)
	case models.IsOfficeDocumentFormat(document.Format):
		h.downloadOfficeDocument(c, document)
	default:
		name := strings.TrimSpace(document.Title)
		if name == "" {
			name = documentID
		}
		extension, mediaType := ".md", "text/markdown; charset=utf-8"
		if document.ImportedFileKind == models.ImportedFileKindText {
			extension, mediaType = ".txt", "text/plain; charset=utf-8"
			if originalExtension := path.Ext(name); originalExtension != "" && originalExtension != "." {
				extension = originalExtension
			}
		}
		if !strings.HasSuffix(strings.ToLower(name), extension) {
			name += extension
		}
		c.Header("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape(name))
		c.Header("Content-Type", mediaType)
		http.ServeContent(c.Writer, c.Request, name, time.Time{}, strings.NewReader(document.ContentMD))
	}
	switch c.Writer.Status() {
	case http.StatusOK, http.StatusPartialContent:
		recordDocumentActivity(c, h.workspace.auditLogRepo, actorID, documentID, "download")
	}
}

func (h *documentAPIHandler) downloadOfficeDocument(c *gin.Context, document *models.Document) {
	blobID := strings.TrimSpace(derefOptionalString(document.SourceBlobID))
	if blobID == "" {
		response.DocumentAttachmentErrAttachmentNotFound.Write(c)
		return
	}
	blob, err := h.workspace.documentAttachmentRepo.GetBlobByBlobID(c.Request.Context(), blobID)
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && blob == nil) {
		response.DocumentAttachmentErrAttachmentNotFound.Write(c)
		return
	}
	if err != nil {
		setRequestErrmsg(c, err, "读取 Office 原文件记录失败")
		response.InternalError(c)
		return
	}
	fileName := strings.TrimSpace(derefOptionalString(document.SourceFileName))
	if fileName == "" {
		fileName = resolveOfficeSourceFileName(document.Title, document.Format)
	}
	if strings.EqualFold(strings.TrimSpace(blob.StorageProvider), string(service.ImageHostingProviderLocal)) {
		h.workspace.serveLocalDocumentAttachment(c, &models.DocumentAttachment{
			ObjectKey: blob.ObjectKey,
			FileName:  fileName,
			MimeType:  resolveOnlyOfficeSourceMimeType(document.Format, document.SourceMimeType),
		}, service.DocumentAttachmentLinkPurposeDownload)
		return
	}
	target, err := h.workspace.resolveOnlyOfficeBlobDownloadURL(c.Request.Context(), *blob, fileName)
	if err != nil || strings.TrimSpace(target) == "" {
		setRequestErrmsg(c, err, "生成 Office 原文件下载地址失败")
		response.InternalError(c)
		return
	}
	response.JSON(c, http.StatusOK, struct {
		DownloadURL string `json:"downloadUrl"`
	}{DownloadURL: target})
}

func (h *documentAPIHandler) readableDocument(c *gin.Context, actorID string) (*models.Document, bool) {
	documentID := strings.TrimSpace(c.Param("docId"))
	if documentID == "" {
		response.WorkspaceErrDocumentIDRequired.Write(c)
		return nil, false
	}
	document, err := h.workspace.visibilityService.GetReadableDocument(c.Request.Context(), documentID, actorID)
	if err != nil {
		writeWorkspaceDocumentAccessError(c, err)
		return nil, false
	}
	return document, true
}
