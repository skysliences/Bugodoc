package handler

import (
	"errors"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/lifei6671/plaindoc/apps/server/internal/server/response"
	"github.com/lifei6671/plaindoc/apps/server/internal/service"
	"github.com/lifei6671/plaindoc/apps/server/internal/storage/models"
	"github.com/lifei6671/plaindoc/apps/server/internal/storage/repository"
	"github.com/oklog/ulid/v2"
	"gorm.io/gorm"
)

const documentAPIMultipartOverhead = 1 << 20

func (h *documentAPIHandler) UploadAttachment(c *gin.Context) {
	if !requireDocumentAPIMultipart(c) {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxWorkspaceAttachmentSizeBytes+documentAPIMultipartOverhead)
	h.workspace.UploadDocumentAttachment(c)
}

func (h *documentAPIHandler) DownloadAttachment(c *gin.Context) {
	actorID, documentID := documentAPIActorID(c), c.Param("docId")
	ctx := c.Request.Context()
	if err := h.workspace.visibilityService.AuthorizeDocumentAttachmentDownload(ctx, documentID, actorID); err != nil {
		writeWorkspaceDocumentAccessError(c, err)
		return
	}
	allowed, err := h.workspace.visibilityService.DocumentExportAllowed(ctx, documentID, actorID)
	if err != nil {
		writeWorkspaceDocumentAccessError(c, err)
		return
	}
	if !allowed {
		writeDocumentExportForbidden(c)
		return
	}
	if !h.requireAPIDocumentPassword(c, documentID, actorID) {
		return
	}
	attachment, err := h.workspace.documentAttachmentRepo.GetByAttachmentID(ctx, c.Param("attachmentId"))
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil &&
		(attachment == nil || attachment.DocumentID != documentID || attachment.Status != models.EntityStatusActive ||
			models.IsPrivateImportedAttachmentObjectKey(attachment.ObjectKey)) {
		response.DocumentAttachmentErrAttachmentNotFound.Write(c)
		return
	}
	if err != nil {
		response.InternalError(c)
		return
	}
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Access-Control-Expose-Headers", "Content-Disposition")
	if attachment.StorageProvider == string(service.ImageHostingProviderLocal) {
		h.workspace.serveLocalDocumentAttachment(c, attachment, service.DocumentAttachmentLinkPurposeDownload)
	} else {
		config, err := h.workspace.imageHostingService.GetConfig(ctx)
		if err != nil {
			response.InternalError(c)
			return
		}
		target, err := h.workspace.resolveNonLocalAttachmentObjectURL(ctx, *attachment, config, service.DocumentAttachmentLinkPurposeDownload)
		if err != nil || target == "" {
			response.InternalError(c)
			return
		}
		writeDocumentAPIDownloadURL(c, target)
	}
	switch c.Writer.Status() {
	case http.StatusOK, http.StatusPartialContent:
		recordDocumentActivity(c, h.workspace.auditLogRepo, actorID, documentID, "download")
	}
}

func writeDocumentAPIDownloadURL(c *gin.Context, target string) {
	response.JSON(c, http.StatusOK, struct {
		DownloadURL string `json:"downloadUrl"`
	}{DownloadURL: target})
}

func (h *documentAPIHandler) DownloadRevision(c *gin.Context) {
	actorID, documentID := documentAPIActorID(c), c.Param("docId")
	if _, ok := h.readableDocument(c, actorID); !ok {
		return
	}
	ctx := c.Request.Context()
	allowed, err := h.workspace.visibilityService.DocumentExportAllowed(ctx, documentID, actorID)
	if err != nil {
		writeWorkspaceDocumentAccessError(c, err)
		return
	}
	if !allowed {
		writeDocumentExportForbidden(c)
		return
	}
	if !h.requireAPIDocumentPassword(c, documentID, actorID) {
		return
	}
	revision := h.getDocumentAPIRevision(c)
	if revision == nil {
		return
	}
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Access-Control-Expose-Headers", "Content-Disposition")
	if revision.ContentMD != nil {
		name := "revision-" + revision.RevisionID + ".md"
		c.Header("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape(name))
		c.Header("Content-Type", "text/markdown; charset=utf-8")
		http.ServeContent(c.Writer, c.Request, name, time.Time{}, strings.NewReader(*revision.ContentMD))
	} else if revision.BlobID != nil && revision.FileName != nil {
		blob, err := h.workspace.documentAttachmentRepo.GetBlobByBlobID(ctx, *revision.BlobID)
		if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && blob == nil) {
			response.DocumentAttachmentErrAttachmentNotFound.Write(c)
			return
		}
		if err != nil {
			response.InternalError(c)
			return
		}
		if blob.StorageProvider == string(service.ImageHostingProviderLocal) {
			h.workspace.serveLocalDocumentAttachment(c, &models.DocumentAttachment{
				ObjectKey: blob.ObjectKey, FileName: *revision.FileName, MimeType: blob.MimeType,
			}, service.DocumentAttachmentLinkPurposeDownload)
		} else {
			target, err := h.workspace.resolveOnlyOfficeBlobDownloadURL(ctx, *blob, *revision.FileName)
			if err != nil || target == "" {
				response.InternalError(c)
				return
			}
			writeDocumentAPIDownloadURL(c, target)
		}
	} else {
		response.WorkspaceErrDocumentFormatInvalid.Write(c)
		return
	}
	switch c.Writer.Status() {
	case http.StatusOK, http.StatusPartialContent:
		recordDocumentActivity(c, h.workspace.auditLogRepo, actorID, documentID, "download")
	}
}

type documentAPISourceWrite struct {
	current    *repository.WorkspaceDocumentRecord
	actorID    string
	generation string
}

func (h *documentAPIHandler) requireSourceWrite(c *gin.Context) (documentAPISourceWrite, bool) {
	var input documentAPISourceWrite
	id, actorID := c.Param("docId"), documentAPIActorID(c)
	ctx := c.Request.Context()
	if err := h.workspace.visibilityService.AuthorizeDocumentFileWrite(ctx, id, actorID); err != nil {
		writeWorkspaceDocumentAccessError(c, err)
		return input, false
	}
	generation, err := h.authorizeDocumentPassword(c, id, actorID, c.GetHeader("X-Document-Password"))
	if err != nil {
		writeDocumentPasswordError(c, err)
		return input, false
	}
	current, err := h.workspace.workspaceRepo.GetDocumentIncludingImportedOriginal(ctx, id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			response.WorkspaceErrDocumentNotFound.Write(c)
		} else {
			response.InternalError(c)
		}
		return input, false
	}
	if !models.IsOfficeDocumentFormat(current.Format) && current.ImportedFileKind != models.ImportedFileKindImage &&
		current.ImportedFileKind != models.ImportedFileKindUnsupported {
		response.WorkspaceErrDocumentFormatInvalid.Write(c)
		return input, false
	}
	return documentAPISourceWrite{current: current, actorID: actorID, generation: generation}, true
}

func (h *documentAPIHandler) ReplaceSource(c *gin.Context) {
	input, ok := h.requireSourceWrite(c)
	if !ok {
		return
	}
	baseVersion, name, content, ok := readDocumentAPISourceForm(c)
	if !ok || !checkDocumentAPISourceVersion(c, input.current, baseVersion) {
		return
	}
	current := input.current
	ctx := c.Request.Context()
	now := time.Now().UTC()

	if models.IsOfficeDocumentFormat(current.Format) {
		mimeType := documentAPIOfficeMIME(current.Format, name, content)
		if mimeType == "" {
			response.WorkspaceErrDocumentFormatInvalid.Write(c)
			return
		}
		blob, err := h.workspace.ensureBlobForContent(ctx, content, mimeType, name, current.SpaceID, current.DocumentID, input.actorID, now)
		if err != nil {
			setRequestErrmsg(c, err, "保存文档源文件失败")
			response.InternalError(c)
			return
		}
		h.saveDocumentAPISource(c, input, blob, name, content, nil, false, now)
		return
	}

	attachment, err := h.getDocumentAPIImportedAttachment(c, current)
	if err != nil {
		writeWorkspaceDocumentAccessError(c, err)
		return
	}
	if !strings.EqualFold(path.Ext(name), path.Ext(attachment.FileName)) {
		response.WorkspaceErrDocumentFormatInvalid.Write(c)
		return
	}
	prefix, extension, mimeType := models.ImportedOriginalObjectPrefix, "", "application/octet-stream"
	if current.ImportedFileKind == models.ImportedFileKindImage {
		mimeType = detectWorkspaceFolderImageContentType(workspaceImportedSource{SourcePath: name, Content: content})
		if mimeType == "" {
			response.WorkspaceErrDocumentFormatInvalid.Write(c)
			return
		}
		prefix, extension = models.ImportedImageObjectPrefix, "."+strings.TrimPrefix(mimeType, "image/")
	}
	staged, err := h.workspace.stageWorkspaceImportedFile(ctx, mimeType, content, prefix, extension, now)
	if err != nil {
		setRequestErrmsg(c, err, "保存导入源文件失败")
		response.InternalError(c)
		return
	}
	if !h.saveDocumentAPISource(c, input, staged.blob, name, nil, attachment, true, now) {
		if err := os.Remove(staged.localPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			setRequestErrmsg(c, err, "清理未登记的源文件失败")
		}
	}
}

func (h *documentAPIHandler) getDocumentAPIImportedAttachment(c *gin.Context, current *repository.WorkspaceDocumentRecord) (*models.DocumentAttachment, error) {
	attachment, err := h.workspace.getImportedFileAttachment(c.Request.Context(), current.DocumentID, current.ImportedFileKind)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, service.ErrDocumentNotFound
	}
	return attachment, err
}

func (h *documentAPIHandler) saveDocumentAPISource(
	c *gin.Context, input documentAPISourceWrite,
	blob *models.DocumentAttachmentBlob, name string, content []byte,
	attachment *models.DocumentAttachment, insertBlob bool, now time.Time,
) bool {
	current := input.current
	documentID := current.DocumentID
	ctx := c.Request.Context()
	base := normalizeWorkspaceContentVersion(current.ContentVersion, current.Version)
	nextVersion, nextContentVersion := current.Version+1, base+1
	revision := &models.DocumentFileRevision{
		DocumentFileRevisionID: strings.ToLower(ulid.Make().String()),
		DocumentID:             documentID, BlobID: blob.BlobID, FileName: name, MimeType: blob.MimeType,
		Version: nextContentVersion, BaseVersion: base, EditorUserID: &input.actorID,
		Source: models.RevisionSourceRemote, CreatedAt: now,
	}
	var saved bool
	var err error
	if attachment == nil {
		saved, err = h.workspace.workspaceRepo.SaveOfficeDocument(ctx, repository.WorkspaceSaveOfficeDocumentParams{
			DocumentID: documentID, BaseContentVersion: base, NextVersion: nextVersion,
			NextContentVersion: nextContentVersion, SourceBlobID: blob.BlobID, SourceFileName: name,
			SourceMimeType: blob.MimeType, ActorUserID: input.actorID, NodeID: current.NodeID,
			SpaceID: current.SpaceID, TouchedAt: now, FileRevision: revision, PasswordGeneration: &input.generation,
		})
	} else {
		previous := &models.DocumentFileRevision{
			DocumentFileRevisionID: strings.ToLower(ulid.Make().String()),
			DocumentID:             documentID, BlobID: attachment.BlobID, FileName: attachment.FileName, MimeType: attachment.MimeType,
			Version: base, BaseVersion: base - 1, EditorUserID: attachment.CreatedByUserID,
			Source: models.RevisionSourceRemote, CreatedAt: attachment.UpdatedAt,
		}
		saved, err = h.workspace.workspaceRepo.ReplaceImportedDocumentFile(ctx, repository.WorkspaceReplaceImportedFileParams{
			DocumentID: documentID, NodeID: current.NodeID, SpaceID: current.SpaceID, ActorUserID: input.actorID,
			BaseContentVersion: base, NextVersion: nextVersion, PasswordGeneration: input.generation,
			CurrentAttachment: attachment, Blob: blob, InsertBlob: insertBlob,
			PreviousRevision: previous, Revision: revision, UpdatedAt: now,
		})
	}
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			response.WorkspaceErrDocumentNotFound.Write(c)
		} else {
			setRequestErrmsg(c, err, "更新文档源文件版本失败")
			response.InternalError(c)
		}
		return false
	}
	if !saved {
		latest, err := h.workspace.workspaceRepo.GetDocumentIncludingImportedOriginal(ctx, documentID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				response.WorkspaceErrDocumentNotFound.Write(c)
			} else {
				response.InternalError(c)
			}
			return false
		}
		if normalizeWorkspaceContentVersion(latest.ContentVersion, latest.Version) == base {
			writeDocumentPasswordError(c, service.ErrDocumentPasswordRequired)
		} else {
			checkDocumentAPISourceVersion(c, latest, base)
		}
		return false
	}
	if h.workspace.renderCache != nil {
		h.workspace.renderCache.PurgeDoc(documentID)
	}
	if attachment == nil && h.workspace.officeHTMLRenderService != nil {
		if err := h.workspace.officeHTMLRenderService.Enqueue(ctx, service.OfficeHTMLRenderTask{
			DocumentID: documentID, SpaceID: current.SpaceID, Format: current.Format,
			ContentVersion: nextContentVersion, SourceBlobID: blob.BlobID, SourceContent: content,
		}); err != nil {
			setRequestErrmsg(c, err, "更新源文件后提交预览渲染失败")
		}
	}
	recordDocumentActivity(c, h.workspace.auditLogRepo, input.actorID, documentID, "edit")
	response.JSON(c, http.StatusOK, struct {
		DocID          string    `json:"docId"`
		Version        int       `json:"version"`
		ContentVersion int       `json:"contentVersion"`
		FileName       string    `json:"fileName"`
		UpdatedAt      time.Time `json:"updatedAt"`
	}{documentID, nextVersion, nextContentVersion, name, now})
	return true
}

func checkDocumentAPISourceVersion(c *gin.Context, document *repository.WorkspaceDocumentRecord, base int) bool {
	current := normalizeWorkspaceContentVersion(document.ContentVersion, document.Version)
	if current != base {
		writeDocumentAPIVersionConflict(c, "currentContentVersion", current)
		return false
	}
	return true
}

func readDocumentAPISourceForm(c *gin.Context) (int, string, []byte, bool) {
	if !requireDocumentAPIMultipart(c) {
		return 0, "", nil, false
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, workspaceImportMaxFileSizeBytes+documentAPIMultipartOverhead)
	if err := c.Request.ParseMultipartForm(2 << 20); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeDocumentAPISourceTooLarge(c)
		} else {
			response.WorkspaceErrSaveDocumentRequest.Write(c)
		}
		return 0, "", nil, false
	}
	defer c.Request.MultipartForm.RemoveAll()
	files := c.Request.MultipartForm.File["file"]
	if len(files) != 1 || files[0] == nil {
		response.DocumentAttachmentErrUploadFileRequired.Write(c)
		return 0, "", nil, false
	}
	base, err := strconv.Atoi(c.Request.PostForm.Get("baseContentVersion"))
	if err != nil || base <= 0 {
		response.Error(c, http.StatusBadRequest, response.CodeInvalidRequest, "baseContentVersion 必须是正整数")
		return 0, "", nil, false
	}
	name := strings.TrimSpace(path.Base(strings.ReplaceAll(files[0].Filename, "\\", "/")))
	if name == "" || name == "/" || models.IsHiddenWorkspaceName(name) || utf8.RuneCountInString(name) > 255 || strings.ContainsFunc(name, unicode.IsControl) {
		response.WorkspaceErrDocumentFormatInvalid.Write(c)
		return 0, "", nil, false
	}
	if files[0].Size > workspaceImportMaxFileSizeBytes {
		writeDocumentAPISourceTooLarge(c)
		return 0, "", nil, false
	}
	file, err := files[0].Open()
	if err != nil {
		response.WorkspaceErrSaveDocumentRequest.Write(c)
		return 0, "", nil, false
	}
	defer file.Close()
	content, err := readWorkspaceImportReaderWithLimit(file, workspaceImportMaxFileSizeBytes)
	if err != nil {
		if errors.Is(err, errWorkspaceImportFileTooLarge) {
			writeDocumentAPISourceTooLarge(c)
		} else {
			response.WorkspaceErrSaveDocumentRequest.Write(c)
		}
		return 0, "", nil, false
	}
	return base, name, content, true
}

func requireDocumentAPIMultipart(c *gin.Context) bool {
	mediaType, _, err := mime.ParseMediaType(c.GetHeader("Content-Type"))
	if err != nil || mediaType != "multipart/form-data" {
		response.Error(c, http.StatusUnsupportedMediaType, response.CodeInvalidRequest, "请求须使用 multipart/form-data")
		return false
	}
	return true
}

func writeDocumentAPISourceTooLarge(c *gin.Context) {
	response.Error(c, http.StatusRequestEntityTooLarge, response.CodeInvalidRequest, "源文件不能超过 32 MiB")
}

func documentAPIOfficeMIME(format models.DocumentFormat, filename string, content []byte) string {
	if strings.ToLower(path.Ext(filename)) != "."+string(format) {
		return ""
	}
	switch format {
	case models.DocumentFormatDOCX:
		if workspaceImportOfficePackageReadable(content, importDetectedTypeDOCX) {
			return officeDocumentMIMEDOCX
		}
	case models.DocumentFormatXLSX:
		if workspaceImportOfficePackageReadable(content, importDetectedTypeXLSX) || workspaceEncryptedWorkbook(content) {
			return officeDocumentMIMEXLSX
		}
	case models.DocumentFormatPDF:
		if workspaceImportPDFReadable(content) {
			return officeDocumentMIMEPDF
		}
	}
	return ""
}
