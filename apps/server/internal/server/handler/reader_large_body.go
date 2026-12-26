package handler

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/lifei6671/plaindoc/apps/server/internal/service"
	"github.com/lifei6671/plaindoc/apps/server/internal/storage/models"
)

const largeReaderBodyMarker = `<template id="plaindoc-reader-large-body"></template>`

// A worker outage should not turn a temporary fallback into a cache entry.
type largeReaderFallback struct{ html []byte }

func (*largeReaderFallback) Error() string { return "reader shell unavailable" }

func (h *readerPageHandler) prepareLargeReaderResponse(
	c *gin.Context, payload readerPagePayload, cacheable bool,
) ([]byte, bool, error) {
	requestContext := c.Request.Context()
	source := payload.Document.ContentMD
	shell := payload
	shell.Document.ContentMD = ""
	shell.PreRenderedLargeBody = true
	if cacheable {
		shell.Viewer = readerPageViewerIdentity{}
	}

	appendVaryHeader(c, "Accept-Encoding")
	compress := acceptsReaderGzip(c.GetHeader("Accept-Encoding"))
	render := func(ctx context.Context) ([]byte, error) {
		plainText := shell.Document.ImportedFileKind == models.ImportedFileKindText
		body, outline, err := service.RenderLargeReaderBody(source, plainText)
		if err != nil {
			return nil, err
		}
		renderedShell := shell
		renderedShell.LargeBodyOutline = outline
		page, rendered := h.renderLargeReaderShell(ctx, renderedShell, body, plainText)
		if compress {
			page, err = gzipReaderHTML(page)
			if err != nil {
				return nil, err
			}
		}
		if !rendered {
			return nil, &largeReaderFallback{html: page}
		}
		return page, nil
	}

	var (
		page      []byte
		renderErr error
	)
	if cacheable && h.renderCache != nil {
		metadata, err := json.Marshal(shell)
		if err != nil {
			return nil, false, err
		}
		metadataHash := sha256.Sum256(metadata)
		sourceHash := sha256.Sum256([]byte(source))
		docID := shell.Document.ID
		cacheKey := h.renderCache.BuildKey(docID, time.Time{}, "large-reader-body",
			hex.EncodeToString(metadataHash[:]), hex.EncodeToString(sourceHash[:]), strconv.FormatBool(compress))
		page, renderErr = h.renderCache.GetOrRender(requestContext, docID, cacheKey, render)
	} else {
		page, renderErr = render(requestContext)
	}
	var fallback *largeReaderFallback
	if errors.As(renderErr, &fallback) {
		page, renderErr = fallback.html, nil
	}
	if renderErr != nil {
		return nil, false, renderErr
	}
	if len(page) == 0 {
		return nil, false, errors.New("large reader rendered an empty page")
	}
	return page, compress, nil
}

func (h *readerPageHandler) renderLargeReaderShell(
	ctx context.Context, payload readerPagePayload, body []byte, plainText bool,
) ([]byte, bool) {
	if h.dispatcher != nil {
		if encoded, err := json.Marshal(payload); err == nil {
			if shell, err := h.renderReaderPayloadByDispatcher(ctx, encoded); err == nil {
				if index := bytes.Index(shell, []byte(largeReaderBodyMarker)); index != -1 {
					page := make([]byte, 0, len(shell)-len(largeReaderBodyMarker)+len(body))
					page = append(page, shell[:index]...)
					page = append(page, body...)
					return append(page, shell[index+len(largeReaderBodyMarker):]...), true
				}
			}
		}
	}
	// Keep the complete body readable if the worker is disabled or unavailable.
	if plainText {
		body = []byte("<pre>" + string(body) + "</pre>")
	}
	return []byte(buildReaderFallbackHTMLWithBody(payload, string(body))), false
}

func acceptsReaderGzip(header string) bool {
	wildcard := false
	for _, item := range strings.Split(header, ",") {
		name, params, _ := strings.Cut(item, ";")
		name = strings.ToLower(strings.TrimSpace(name))
		if name != "gzip" && name != "*" {
			continue
		}
		allowed := true
		for _, param := range strings.Split(params, ";") {
			key, value, _ := strings.Cut(param, "=")
			if strings.EqualFold(strings.TrimSpace(key), "q") {
				quality, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
				allowed = err == nil && quality > 0 && quality <= 1
				break
			}
		}
		if name == "gzip" {
			return allowed
		}
		wildcard = allowed
	}
	return wildcard
}

func gzipReaderHTML(html []byte) ([]byte, error) {
	var buffer bytes.Buffer
	writer, err := gzip.NewWriterLevel(&buffer, gzip.BestSpeed)
	if err != nil {
		return nil, err
	}
	_, writeErr := writer.Write(html)
	if err := errors.Join(writeErr, writer.Close()); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}
