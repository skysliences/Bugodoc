package handler

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/lifei6671/plaindoc/apps/server/internal/pkg/rendercache"
	"github.com/lifei6671/plaindoc/apps/server/internal/service"
	"github.com/lifei6671/plaindoc/apps/server/internal/ssr/pool"
)

func TestLargeReaderResponseCachePreservesRichMarkdownSignal(t *testing.T) {
	h := newCachedReaderForTest(t)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/r/space/document", nil)
	payload := readerPagePayload{Document: service.ReaderDocumentViewModel{
		ID:        "document",
		ContentMD: "<div>Rich Markdown</div>\n\n" + strings.Repeat("Standard paragraph.\n\n", 7000),
	}}

	page, _, err := h.prepareLargeReaderResponse(c, payload, true)
	if !errors.Is(err, service.ErrLargeReaderNeedsSSR) || len(page) != 0 {
		t.Fatalf("want SSR retry signal and no fast response, got %v and %d bytes", err, len(page))
	}
}

func TestLargeReaderResponseCachePreservesWorkerFallbackBody(t *testing.T) {
	h := newCachedReaderForTest(t)
	payload := readerPagePayload{Document: service.ReaderDocumentViewModel{
		ID:        "document",
		ContentMD: strings.Repeat("Standard paragraph.\n\n", 7000) + "\n# Last heading\n",
	}}
	for _, encoding := range []string{"identity", "gzip"} {
		t.Run(encoding, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodGet, "/r/space/document", nil)
			c.Request.Header.Set("Accept-Encoding", encoding)

			h.renderReaderPayload(c, http.StatusOK, "space", "document", payload, true)
			if recorder.Code != http.StatusOK || recorder.Body.Len() == 0 {
				t.Fatalf("want nonempty fallback page, got HTTP %d and %d bytes", recorder.Code, recorder.Body.Len())
			}
			body := recorder.Body.Bytes()
			if encoding == "gzip" {
				if recorder.Header().Get("Content-Encoding") != "gzip" {
					t.Fatalf("want gzip encoding, got %q", recorder.Header().Get("Content-Encoding"))
				}
				reader, err := gzip.NewReader(bytes.NewReader(body))
				if err != nil {
					t.Fatal(err)
				}
				body, err = io.ReadAll(reader)
				_ = reader.Close()
				if err != nil {
					t.Fatal(err)
				}
			}
			if !bytes.Contains(body, []byte("reader-fallback-notice")) || !bytes.Contains(body, []byte("<h1>Last heading</h1>")) {
				t.Fatal("fallback page is missing the fallback notice or final heading")
			}
		})
	}
	if entries, _, _ := h.renderCache.Stats(); entries != 0 {
		t.Fatalf("worker fallback must not be cached, got %d entries", entries)
	}
}

func newCachedReaderForTest(t *testing.T) *readerPageHandler {
	t.Helper()
	cache, err := rendercache.New("test", rendercache.Options{MaxBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	return &readerPageHandler{renderCache: cache, dispatcher: pool.NewDispatcher(nil)}
}
