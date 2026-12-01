package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/lifei6671/plaindoc/apps/server/internal/server/response"
	"github.com/lifei6671/plaindoc/apps/server/internal/storage/models"
)

const documentAPIKeyTestPath = "/api/admin/me/api-keys"

type documentAPIKeyTestSummary struct {
	ID         string
	Name       string
	Scopes     []string
	CreatedAt  string
	LastUsedAt *string
}

type documentAPITestResult struct {
	DocID     string
	NodeID    string
	Version   int
	UpdatedAt string
}

type documentAPITestClient struct {
	serve func(*http.Request) *httptest.ResponseRecorder
}

func (c documentAPITestClient) call(t *testing.T, method, path, token, body string, status int) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	return c.check(t, req, status)
}

func (c documentAPITestClient) check(t *testing.T, req *http.Request, status int) *httptest.ResponseRecorder {
	t.Helper()
	rec := c.serve(req)
	if rec.Code != status {
		t.Fatalf("%s %s: HTTP %d, want %d (%s)", req.Method, req.URL.Path, rec.Code, status, rec.Body.String())
	}
	code := decodeJSONResultCode(t, rec.Body.Bytes())
	if (code == response.SuccessCode) != (status >= 200 && status < 300) {
		t.Fatalf("%s %s: unexpected business code %d (%s)", req.Method, req.URL.Path, code, rec.Body.String())
	}
	return rec
}

func (c documentAPITestClient) newKey(t *testing.T, session, name, scopes string) (documentAPIKeyTestSummary, string) {
	t.Helper()
	rec := c.call(t, http.MethodPost, documentAPIKeyTestPath, session,
		fmt.Sprintf(`{"name":%q,"scopes":%s}`, name, scopes), http.StatusOK)
	result := decodeJSONResultData[struct {
		Key   documentAPIKeyTestSummary
		Token string
	}](t, rec.Body.Bytes())
	if result.Token == "" || result.Key.ID == "" || result.Key.Name != name ||
		result.Key.CreatedAt == "" || result.Key.LastUsedAt != nil || len(result.Key.Scopes) == 0 {
		t.Fatal("expected a one-time token and key summary on creation")
	}
	if !strings.Contains(rec.Header().Get("Cache-Control"), "no-store") {
		t.Fatal("key creation must prevent caching the secret")
	}
	return result.Key, result.Token
}

func TestRouter_DocumentAPIKeyLifecycleAndIsolation(t *testing.T) {
	t.Setenv("GIN_TRUSTED_PROXIES", "")
	database, serve := setupAuthTestRouter(t)
	t.Cleanup(func() { _ = database.Close() })
	client := documentAPITestClient{serve: serve}
	ownerID, _, ownerSession := registerAccessUser(t, serve, "document-api-owner@example.test")
	_, _, otherSession := registerAccessUser(t, serve, "document-api-other@example.test")
	const spaceID = "api-lifecycle-space"
	seedSpaceForWorkspaceCreateNode(t, database, ownerID, spaceID, "member")
	const createPath = "/api/v1/spaces/" + spaceID + "/documents"
	const createBody = `{"title":"CI notes","contentMd":"# Initial content"}`

	client.call(t, http.MethodPost, documentAPIKeyTestPath, ownerSession, `{"name":"Invalid","scopes":["*"]}`, http.StatusBadRequest)
	creatorKey, creatorToken := client.newKey(t, ownerSession, "Creator", `["documents:create"]`)
	_, editorToken := client.newKey(t, ownerSession, "Editor", `["documents:update"]`)
	client.call(t, http.MethodPost, createPath, "", createBody, http.StatusUnauthorized)
	client.call(t, http.MethodPost, createPath, ownerSession, createBody, http.StatusUnauthorized)
	client.call(t, http.MethodPost, createPath, creatorToken+"-invalid", createBody, http.StatusUnauthorized)
	client.call(t, http.MethodPost, createPath, editorToken, createBody, http.StatusForbidden)
	client.call(t, http.MethodGet, documentAPIKeyTestPath, creatorToken, "", http.StatusForbidden)
	client.call(t, http.MethodDelete, documentAPIKeyTestPath+"/"+creatorKey.ID, otherSession, "", http.StatusNotFound)
	cookieOnly := httptest.NewRequest(http.MethodPost, createPath, strings.NewReader(createBody))
	cookieOnly.Header.Set("Content-Type", "application/json")
	cookieOnly.AddCookie(&http.Cookie{Name: "accessToken", Value: creatorToken})
	client.check(t, cookieOnly, http.StatusUnauthorized)

	created := client.call(t, http.MethodPost, createPath, creatorToken, createBody, http.StatusCreated)
	doc := decodeJSONResultData[documentAPITestResult](t, created.Body.Bytes())
	if doc.DocID == "" || doc.NodeID == "" || doc.Version != 1 {
		t.Fatalf("unexpected creation response: %+v", doc)
	}
	updatePath := "/api/v1/documents/" + doc.DocID
	const updateBody = `{"baseVersion":1,"contentMd":"# Updated content"}`
	client.call(t, http.MethodPut, updatePath, creatorToken, updateBody, http.StatusForbidden)
	client.call(t, http.MethodPut, updatePath, editorToken, `{"baseVersion":1}`, http.StatusBadRequest)
	client.call(t, http.MethodPut, updatePath, editorToken, updateBody, http.StatusOK)
	ordinaryAPI := httptest.NewRequest(http.MethodGet, "/api/docs/"+doc.DocID, nil)
	ordinaryAPI.Header.Set("Authorization", "Bearer "+editorToken)
	if rec := serve(ordinaryAPI); decodeJSONResultCode(t, rec.Body.Bytes()) == response.SuccessCode {
		t.Fatal("the token read a private document through the website API")
	}

	list := client.call(t, http.MethodGet, documentAPIKeyTestPath, ownerSession, "", http.StatusOK)
	if strings.Contains(list.Body.String(), creatorToken) || strings.Contains(list.Body.String(), editorToken) {
		t.Fatal("listing keys leaked a secret")
	}
	own := decodeJSONResultData[struct{ Items []documentAPIKeyTestSummary }](t, list.Body.Bytes())
	if len(own.Items) != 2 {
		t.Fatalf("expected two keys, got %d", len(own.Items))
	}
	for _, key := range own.Items {
		if key.LastUsedAt == nil {
			t.Fatalf("key %s has no recorded usage", key.ID)
		}
	}
	list = client.call(t, http.MethodGet, documentAPIKeyTestPath, otherSession, "", http.StatusOK)
	if keys := decodeJSONResultData[struct{ Items []documentAPIKeyTestSummary }](t, list.Body.Bytes()); len(keys.Items) != 0 {
		t.Fatal("another user can list keys belonging to the owner")
	}
	client.call(t, http.MethodDelete, documentAPIKeyTestPath+"/"+creatorKey.ID, ownerSession, "", http.StatusOK)
	client.call(t, http.MethodPost, createPath, creatorToken, createBody, http.StatusUnauthorized)

	setUser := func(updates map[string]any) {
		t.Helper()
		if err := database.ORM.Model(&models.User{}).Where(models.UserColumns.UserID+" = ?", ownerID).
			Updates(updates).Error; err != nil {
			t.Fatal(err)
		}
	}
	setUser(map[string]any{models.UserColumns.LoginIPAddressesJSON: `["192.0.2.1"]`})
	foreign := httptest.NewRequest(http.MethodPut, updatePath, strings.NewReader(`{"baseVersion":2,"contentMd":""}`))
	foreign.Header.Set("Authorization", "Bearer "+editorToken)
	foreign.Header.Set("Content-Type", "application/json")
	foreign.RemoteAddr = "198.51.100.10:1234"
	foreign.Header.Set("X-Forwarded-For", "192.0.2.1")
	client.check(t, foreign, http.StatusForbidden)
	client.call(t, http.MethodPut, updatePath, editorToken, `{"baseVersion":2,"contentMd":""}`, http.StatusOK)
	setUser(map[string]any{models.UserColumns.Status: models.EntityStatusBanned})
	client.call(t, http.MethodPut, updatePath, editorToken, `{"baseVersion":3,"contentMd":"blocked"}`, http.StatusUnauthorized)
	setUser(map[string]any{
		models.UserColumns.Status:        models.EntityStatusActive,
		models.UserColumns.MFAGeneration: 100,
	})
	client.call(t, http.MethodPut, updatePath, editorToken, `{"baseVersion":3,"contentMd":"old security generation"}`, http.StatusUnauthorized)
}

func TestRouter_DocumentAPIUsesLivePermissionsPasswordAndVersions(t *testing.T) {
	database, serve := setupAuthTestRouter(t)
	t.Cleanup(func() { _ = database.Close() })
	client := documentAPITestClient{serve: serve}
	ownerID, _, ownerSession := registerAccessUser(t, serve, "document-api-space-owner@example.test")
	memberID, _, memberSession := registerAccessUser(t, serve, "document-api-member@example.test")
	const spaceID = "api-permissions-space"
	const otherSpaceID = "api-permissions-other-space"
	seedSpaceForWorkspaceCreateNode(t, database, ownerID, spaceID, "member")
	seedSpaceForWorkspaceCreateNode(t, database, ownerID, otherSpaceID, "member")
	seedSpaceMemberForAccess(t, database, spaceID, memberID, "reader")
	const scopes = `["documents:create","documents:update"]`
	_, ownerToken := client.newKey(t, ownerSession, "Owner automation", scopes)
	_, memberToken := client.newKey(t, memberSession, "Member automation", scopes)

	folder := func(space string) string {
		t.Helper()
		rec := client.call(t, http.MethodPost, "/api/spaces/"+space+"/nodes", ownerSession, `{"type":"folder","title":"Reports"}`, http.StatusOK)
		return decodeJSONResultData[documentAPITestResult](t, rec.Body.Bytes()).NodeID
	}
	parentID, foreignParentID := folder(spaceID), folder(otherSpaceID)
	const createPath = "/api/v1/spaces/" + spaceID + "/documents"
	client.call(t, http.MethodPost, createPath, memberToken, `{"title":"Reader cannot create"}`, http.StatusForbidden)
	client.call(t, http.MethodPost, createPath, ownerToken,
		fmt.Sprintf(`{"title":"Wrong parent","parentId":%q}`, foreignParentID), http.StatusBadRequest)
	created := client.call(t, http.MethodPost, createPath, ownerToken,
		fmt.Sprintf(`{"title":"Report","parentId":%q,"documentIdentifier":"ci-report","contentMd":"# Initial content"}`, parentID),
		http.StatusCreated)
	doc := decodeJSONResultData[documentAPITestResult](t, created.Body.Bytes())
	var node models.Node
	if err := database.ORM.Where(models.NodeColumns.NodeID+" = ?", doc.NodeID).Take(&node).Error; err != nil {
		t.Fatal(err)
	}
	if node.Type != models.NodeTypeDoc || node.ParentNodeID == nil || *node.ParentNodeID != parentID ||
		node.ReaderSlug == nil || *node.ReaderSlug != "ci-report" || node.CreatedByUserID == nil || *node.CreatedByUserID != ownerID {
		t.Fatalf("unexpected node created via API: %+v", node)
	}

	updatePath := "/api/v1/documents/" + doc.DocID
	permissionPath := "/api/docs/" + doc.DocID + "/permissions/" + memberID
	lockPath := "/api/docs/" + doc.DocID + "/lock"
	const memberUpdate = `{"baseVersion":1,"contentMd":"# Confidential revised content"}`
	client.call(t, http.MethodPut, updatePath, memberToken, memberUpdate, http.StatusForbidden)
	client.call(t, http.MethodPut, permissionPath, ownerSession, `{"access":"edit_no_copy"}`, http.StatusOK)
	client.call(t, http.MethodPost, createPath, memberToken, `{"title":"Per-document permission does not grant create"}`, http.StatusForbidden)
	updated := client.call(t, http.MethodPut, updatePath, memberToken, memberUpdate, http.StatusOK)
	result := decodeJSONResultData[documentAPITestResult](t, updated.Body.Bytes())
	if result.DocID != doc.DocID || result.Version != 2 || result.UpdatedAt == "" ||
		strings.Contains(updated.Body.String(), "Confidential revised content") {
		t.Fatal("expected only document metadata in the update response")
	}
	stale := client.call(t, http.MethodPut, updatePath, memberToken, memberUpdate, http.StatusConflict)
	conflict := decodeJSONResultData[struct{ CurrentVersion int }](t, stale.Body.Bytes())
	if conflict.CurrentVersion != 2 || strings.Contains(stale.Body.String(), "Confidential revised content") {
		t.Fatal("the version conflict must only disclose the current version")
	}

	client.call(t, http.MethodPut, permissionPath, ownerSession, `{"access":"read"}`, http.StatusOK)
	const ownerUpdate = `{"baseVersion":2,"contentMd":"# Final content"}`
	client.call(t, http.MethodPut, updatePath, memberToken, ownerUpdate, http.StatusForbidden)
	client.call(t, http.MethodPut, lockPath, ownerSession, `{"password":"report-password"}`, http.StatusOK)
	denied := client.call(t, http.MethodPut, updatePath, memberToken, ownerUpdate, http.StatusForbidden)
	if decodeJSONResultCode(t, denied.Body.Bytes()) == response.ResolveErrorCode(response.CodeDocumentPasswordRequired) {
		t.Fatal("an unauthorized editor was told the document is locked")
	}
	locked := client.call(t, http.MethodPut, updatePath, ownerToken, ownerUpdate, http.StatusForbidden)
	if decodeJSONResultCode(t, locked.Body.Bytes()) != response.ResolveErrorCode(response.CodeDocumentPasswordRequired) {
		t.Fatalf("expected document password required, got %s", locked.Body.String())
	}
	client.call(t, http.MethodPut, updatePath, ownerToken,
		`{"baseVersion":2,"contentMd":"# Final content","documentPassword":"wrong-password"}`, http.StatusBadRequest)
	client.call(t, http.MethodPut, updatePath, ownerToken,
		`{"baseVersion":2,"contentMd":"# Final content","documentPassword":"report-password"}`, http.StatusOK)

	var revisions []models.DocumentRevision
	if err := database.ORM.Where(models.DocumentRevisionColumns.DocumentID+" = ?", doc.DocID).
		Order(models.DocumentRevisionColumns.Version).Find(&revisions).Error; err != nil {
		t.Fatal(err)
	}
	wantActors := []string{ownerID, memberID, ownerID}
	wantContent := []string{"# Initial content", "# Confidential revised content", "# Final content"}
	if len(revisions) != len(wantActors) {
		t.Fatalf("expected exactly three revisions, got %d", len(revisions))
	}
	for index, rev := range revisions {
		if rev.Version != index+1 || rev.BaseVersion != index || rev.EditorUserID == nil ||
			*rev.EditorUserID != wantActors[index] || rev.ContentMD != wantContent[index] {
			t.Fatalf("unexpected API document revision: %+v", rev)
		}
	}
	var edits int64
	if err := database.ORM.Model(&models.AuditLog{}).
		Where(models.AuditLogColumns.TargetID+" = ?", doc.DocID).
		Where(models.AuditLogColumns.Module+" = ?", "document_activity").
		Where(models.AuditLogColumns.Action+" = ?", "edit").Count(&edits).Error; err != nil || edits != 2 {
		t.Fatalf("expected two audited edits, got %d: %v", edits, err)
	}
}

func TestRouter_DocumentAPIAppendsAndReplacesContent(t *testing.T) {
	database, serve := setupAuthTestRouter(t)
	t.Cleanup(func() { _ = database.Close() })
	client := documentAPITestClient{serve: serve}
	ownerID, _, session := registerAccessUser(t, serve, "document-api-append@example.test")
	const spaceID = "api-append-space"
	seedSpaceForWorkspaceCreateNode(t, database, ownerID, spaceID, "member")
	_, creatorToken := client.newKey(t, session, "Creator", `["documents:create"]`)
	_, editorToken := client.newKey(t, session, "Editor", `["documents:update"]`)
	created := client.call(t, http.MethodPost, "/api/v1/spaces/"+spaceID+"/documents", creatorToken,
		`{"title":"Append and replace","contentMd":"# First"}`, http.StatusCreated)
	doc := decodeJSONResultData[documentAPITestResult](t, created.Body.Bytes())
	updatePath := "/api/v1/documents/" + doc.DocID
	appendPath := updatePath + "/append"
	const firstAppend = `{"baseVersion":1,"contentMd":" trailing\n"}`
	client.call(t, http.MethodPost, appendPath, creatorToken, firstAppend, http.StatusForbidden)
	client.call(t, http.MethodPost, appendPath, editorToken, `{"baseVersion":1,"contentMd":""}`, http.StatusBadRequest)
	appended := client.call(t, http.MethodPost, appendPath, editorToken, firstAppend, http.StatusOK)
	result := decodeJSONResultData[documentAPITestResult](t, appended.Body.Bytes())
	if result.DocID != doc.DocID || result.Version != 2 || result.UpdatedAt == "" || strings.Contains(appended.Body.String(), "trailing") {
		t.Fatalf("expected only document metadata after appending: %s", appended.Body.String())
	}
	stale := client.call(t, http.MethodPost, appendPath, editorToken, firstAppend, http.StatusConflict)
	conflict := decodeJSONResultData[map[string]int](t, stale.Body.Bytes())
	if len(conflict) != 1 || conflict["currentVersion"] != 2 {
		t.Fatalf("expected only the current version for a duplicate retry: %s", stale.Body.String())
	}

	client.call(t, http.MethodPut, "/api/docs/"+doc.DocID+"/lock", session, `{"password":"append-password"}`, http.StatusOK)
	locked := client.call(t, http.MethodPost, appendPath, editorToken, `{"baseVersion":2,"contentMd":"\n## Next"}`, http.StatusForbidden)
	if decodeJSONResultCode(t, locked.Body.Bytes()) != response.ResolveErrorCode(response.CodeDocumentPasswordRequired) {
		t.Fatalf("expected document password required: %s", locked.Body.String())
	}
	client.call(t, http.MethodPost, appendPath, editorToken,
		`{"baseVersion":2,"contentMd":"\n## Next","documentPassword":"append-password"}`, http.StatusOK)
	client.call(t, http.MethodPut, updatePath, editorToken,
		`{"baseVersion":3,"contentMd":"Replacement","documentPassword":"append-password"}`, http.StatusOK)

	var revisions []models.DocumentRevision
	if err := database.ORM.Where(models.DocumentRevisionColumns.DocumentID+" = ?", doc.DocID).
		Order(models.DocumentRevisionColumns.Version).Find(&revisions).Error; err != nil {
		t.Fatal(err)
	}
	wantContent := []string{"# First", "# First trailing\n", "# First trailing\n\n## Next", "Replacement"}
	if len(revisions) != len(wantContent) {
		t.Fatalf("expected exactly %d revisions, got %d", len(wantContent), len(revisions))
	}
	for index, version := range revisions {
		if version.Version != index+1 || version.BaseVersion != index || version.ContentMD != wantContent[index] {
			t.Fatalf("unexpected revision %d: %+v", index+1, version)
		}
	}
}
