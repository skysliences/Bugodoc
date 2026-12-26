package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/lifei6671/plaindoc/apps/server/internal/storage/models"
	"gorm.io/gorm"
)

func TestRouter_ReaderLoadsDocumentBodyOnce(t *testing.T) {
	database, serve := setupAuthTestRouter(t)
	t.Cleanup(func() { _ = database.Close() })
	_, _, token := registerAccessUser(t, serve, "reader-query-owner@example.com")

	request := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		return serve(req)
	}
	create := request(http.MethodPost, "/api/spaces", `{"name":"阅读页查询测试"}`)
	if create.Code != http.StatusOK {
		t.Fatalf("create space returned %d: %s", create.Code, create.Body.String())
	}
	space := decodeJSONResultData[struct{ ID, ExampleDocumentID string }](t, create.Body.Bytes())
	const bodyMarker = "reader-body-query-fixture"
	markdown := strings.Repeat("A reader fixture paragraph.\n\n", 500) + bodyMarker
	if err := database.ORM.Model(&models.Document{}).
		Where(models.DocumentColumns.DocumentID+" = ?", space.ExampleDocumentID).
		Update(models.DocumentColumns.ContentMD, markdown).Error; err != nil {
		t.Fatal(err)
	}

	var bodyQueries atomic.Int32
	err := database.ORM.Callback().Query().After("gorm:query").Register("test:count_reader_body_queries", func(tx *gorm.DB) {
		if strings.Contains(tx.Statement.SQL.String(), models.DocumentColumns.ContentMD) {
			bodyQueries.Add(1)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	reader := request(http.MethodGet, "/r/"+space.ID+"/"+space.ExampleDocumentID, "")
	if reader.Code != http.StatusOK || !strings.Contains(reader.Body.String(), bodyMarker) {
		t.Fatalf("reader did not return the document body, status %d", reader.Code)
	}
	if got := bodyQueries.Load(); got != 1 {
		t.Fatalf("reader selected document content %d times, want 1", got)
	}

	// Clients of the existing document API still need the full source.
	document := request(http.MethodGet, "/api/docs/"+space.ExampleDocumentID, "")
	if document.Code != http.StatusOK || !strings.Contains(document.Body.String(), bodyMarker) {
		t.Fatalf("document API did not return the source, status %d", document.Code)
	}
}
