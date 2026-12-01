package server

import (
	"bytes"
	"mime"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/lifei6671/plaindoc/apps/server/internal/server/response"
	"github.com/lifei6671/plaindoc/apps/server/internal/storage/models"
)

func TestRouter_DocumentAPICatalogAndContentRespectLiveAccess(t *testing.T) {
	database, serve := setupAuthTestRouter(t)
	t.Cleanup(func() { _ = database.Close() })
	client := documentAPITestClient{serve: serve}
	ownerID, _, ownerSession := registerAccessUser(t, serve, "api-catalog-owner@example.test")
	readerID, _, readerSession := registerAccessUser(t, serve, "api-catalog-reader@example.test")
	const publicSpace = "catalog-public-space"
	const privateSpace = "catalog-private-space"
	seedSpaceForWorkspaceCreateNode(t, database, ownerID, publicSpace, "public")
	seedSpaceForWorkspaceCreateNode(t, database, ownerID, privateSpace, "member")
	seedHomepageSearchConfig(t, database)
	_, createKey := client.newKey(t, ownerSession, "Creator", `["documents:create"]`)
	_, readKey := client.newKey(t, readerSession, "Reader", `["documents:read"]`)

	const create = "/api/v1/spaces/" + publicSpace + "/documents"
	publicDoc := decodeJSONResultData[documentAPITestResult](t, client.call(t, http.MethodPost,
		create, createKey, `{"title":"Public notes","contentMd":"Catalog confidential body"}`, http.StatusCreated).Body.Bytes())
	privateDoc := decodeJSONResultData[documentAPITestResult](t, client.call(t, http.MethodPost,
		create, createKey, `{"title":"Member notes","contentMd":"Member secret"}`, http.StatusCreated).Body.Bytes())
	client.call(t, http.MethodPut, "/api/docs/"+privateDoc.DocID+"/visibility", ownerSession,
		`{"visibility":"member"}`, http.StatusOK)

	client.call(t, http.MethodGet, "/api/v1/spaces", createKey, "", http.StatusForbidden)
	client.call(t, http.MethodGet, "/api/v1/spaces?pageSize=101", readKey, "", http.StatusBadRequest)
	client.call(t, http.MethodGet, "/api/v1/documents/search", readKey, "", http.StatusBadRequest)
	list := client.call(t, http.MethodGet, "/api/v1/spaces?pageSize=20", readKey, "", http.StatusOK).Body.String()
	if !strings.Contains(list, publicSpace) || strings.Contains(list, privateSpace) {
		t.Fatalf("space catalog leaked access or missed a readable space: %s", list)
	}
	client.call(t, http.MethodGet, "/api/v1/spaces/"+privateSpace+"/tree", readKey, "", http.StatusForbidden)
	const treePath = "/api/v1/spaces/" + publicSpace + "/tree"
	tree := client.call(t, http.MethodGet, treePath, readKey, "", http.StatusOK).Body.String()
	if !strings.Contains(tree, publicDoc.DocID) || strings.Contains(tree, privateDoc.DocID) {
		t.Fatalf("tree leaked a restricted document or dropped a public document: %s", tree)
	}
	client.call(t, http.MethodGet, "/api/v1/documents/"+privateDoc.DocID, readKey, "", http.StatusForbidden)
	seedSpaceMemberForAccess(t, database, publicSpace, readerID, "reader")
	seedSpaceMemberForAccess(t, database, privateSpace, readerID, "reader")
	list = client.call(t, http.MethodGet, "/api/v1/spaces", readKey, "", http.StatusOK).Body.String()
	if !strings.Contains(list, privateSpace) {
		t.Fatalf("reader cannot discover an empty member-only space: %s", list)
	}
	tree = client.call(t, http.MethodGet, treePath, readKey, "", http.StatusOK).Body.String()
	if !strings.Contains(tree, privateDoc.DocID) {
		t.Fatalf("current membership was not applied to tree: %s", tree)
	}
	client.call(t, http.MethodPut, "/api/docs/"+privateDoc.DocID+"/permissions/"+readerID, ownerSession,
		`{"access":"denied"}`, http.StatusOK)
	tree = client.call(t, http.MethodGet, treePath, readKey, "", http.StatusOK).Body.String()
	if strings.Contains(tree, privateDoc.DocID) {
		t.Fatalf("tree exposed a document with an explicit access denial: %s", tree)
	}

	publicPath := "/api/v1/documents/" + publicDoc.DocID
	publicPermissionPath := "/api/docs/" + publicDoc.DocID + "/permissions/" + readerID
	metadata := client.call(t, http.MethodGet, publicPath, readKey, "", http.StatusOK).Body.String()
	if strings.Contains(metadata, "Catalog confidential body") {
		t.Fatalf("metadata returned body without opt-in: %s", metadata)
	}
	client.call(t, http.MethodPut, publicPermissionPath, ownerSession, `{"access":"edit_no_copy"}`, http.StatusOK)
	client.call(t, http.MethodGet, publicPath+"?includeContent=true", readKey, "", http.StatusForbidden)
	const searchPath = "/api/v1/documents/search?q=notes"
	search := client.call(t, http.MethodGet, searchPath, readKey, "", http.StatusOK).Body.String()
	if !strings.Contains(search, publicDoc.DocID) || strings.Contains(search, privateDoc.DocID) ||
		strings.Contains(search, `"snippet"`) || strings.Contains(search, "Catalog confidential body") {
		t.Fatalf("results must apply document access and contain no snippets: %s", search)
	}
	client.call(t, http.MethodPut, publicPermissionPath, ownerSession, `{"access":"read"}`, http.StatusOK)
	client.call(t, http.MethodPut, "/api/docs/"+publicDoc.DocID+"/lock", ownerSession, `{"password":"catalog-password"}`, http.StatusOK)
	metadata = client.call(t, http.MethodGet, publicPath, readKey, "", http.StatusOK).Body.String()
	if !strings.Contains(metadata, `"locked":true`) || strings.Contains(metadata, "Catalog confidential body") {
		t.Fatalf("locked metadata exposed the body or did not advertise the lock: %s", metadata)
	}
	search = client.call(t, http.MethodGet, searchPath, readKey, "", http.StatusOK).Body.String()
	if strings.Contains(search, publicDoc.DocID) {
		t.Fatalf("search returned a locked document: %s", search)
	}
	client.call(t, http.MethodGet, publicPath+"?includeContent=true", readKey, "", http.StatusForbidden)
	req := httptest.NewRequest(http.MethodGet, publicPath+"?includeContent=true", nil)
	req.Header.Set("Authorization", "Bearer "+readKey)
	req.Header.Set("X-Document-Password", "catalog-password")
	content := client.check(t, req, http.StatusOK).Body.String()
	if !strings.Contains(content, `"contentMd":"Catalog confidential body"`) {
		t.Fatalf("authorized content read failed: %s", content)
	}
	client.call(t, http.MethodGet, publicPath+"/download", readKey, "", http.StatusForbidden)
}

func TestRouter_DocumentAPIExportsOriginalFilesWithCurrentPermissions(t *testing.T) {
	t.Chdir(t.TempDir())
	database, serve := setupAuthTestRouter(t)
	t.Cleanup(func() { _ = database.Close() })
	client := documentAPITestClient{serve: serve}
	ownerID, _, ownerSession := registerAccessUser(t, serve, "api-download-owner@example.test")
	readerID, _, readerSession := registerAccessUser(t, serve, "api-download-reader@example.test")
	const spaceID = "catalog-file-space"
	seedSpaceForWorkspaceCreateNode(t, database, ownerID, spaceID, "member")
	seedSpaceMemberForAccess(t, database, spaceID, readerID, "reader")
	_, readKey := client.newKey(t, readerSession, "Reader", `["documents:read"]`)
	_, exportKey := client.newKey(t, readerSession, "Exporter", `["documents:export"]`)
	const fileName = "资料.dat"
	originalBytes := []byte{0, 38, 255, 1, 2, 3}
	body, contentType := buildWorkspaceImportMultipartBody(t, "", map[string][]byte{fileName: originalBytes})
	req := httptest.NewRequest(http.MethodPost, "/api/spaces/"+spaceID+"/imports", body)
	req.Header.Set("Authorization", "Bearer "+ownerSession)
	req.Header.Set("Content-Type", contentType)
	client.check(t, req, http.StatusOK)

	treeResult := client.call(t, http.MethodGet, "/api/v1/spaces/"+spaceID+"/tree", readKey, "", http.StatusOK)
	tree := decodeJSONResultData[struct {
		Items []struct {
			Title            string
			DocumentID       string `json:"documentId"`
			ImportedFileKind models.ImportedFileKind
		}
	}](t, treeResult.Body.Bytes())
	if len(tree.Items) != 1 || tree.Items[0].Title != fileName ||
		tree.Items[0].DocumentID == "" || tree.Items[0].ImportedFileKind != models.ImportedFileKindUnsupported {
		t.Fatalf("original file not discoverable in API tree: %s", treeResult.Body.String())
	}
	documentID := tree.Items[0].DocumentID
	client.call(t, http.MethodPatch, "/api/nodes/"+documentID, ownerSession, `{"title":"新名称.dat"}`, http.StatusOK)
	path := "/api/v1/documents/" + documentID
	metadata := client.call(t, http.MethodGet, path, readKey, "", http.StatusOK).Body.String()
	if !strings.Contains(metadata, `"title":"新名称.dat"`) || !strings.Contains(metadata, `"sourceFileName":"资料.dat"`) {
		t.Fatalf("expected the node display title and original file name: %s", metadata)
	}
	download := httptest.NewRequest(http.MethodGet, path+"/download", nil)
	download.Header.Set("Authorization", "Bearer "+exportKey)
	result := serve(download)
	disposition, params, err := mime.ParseMediaType(result.Header().Get("Content-Disposition"))
	if result.Code != http.StatusOK || err != nil || disposition != "attachment" || params["filename"] != fileName ||
		!bytes.Equal(result.Body.Bytes(), originalBytes) {
		t.Fatalf("download failed to preserve the original file: HTTP %d, %s", result.Code, result.Body.String())
	}
	permissionPath := "/api/docs/" + documentID + "/permissions/" + readerID
	client.call(t, http.MethodPut, permissionPath, ownerSession, `{"exportDenied":true}`, http.StatusOK)
	client.call(t, http.MethodGet, path+"/download", exportKey, "", http.StatusForbidden)
	client.call(t, http.MethodPut, permissionPath, ownerSession, `{"exportDenied":false}`, http.StatusOK)
	client.call(t, http.MethodPut, "/api/docs/"+documentID+"/lock", ownerSession, `{"password":"file-password"}`, http.StatusOK)
	denied := client.call(t, http.MethodGet, path+"/download", exportKey, "", http.StatusForbidden)
	if decodeJSONResultCode(t, denied.Body.Bytes()) != response.ResolveErrorCode(response.CodeDocumentPasswordRequired) {
		t.Fatalf("expected document password required: %s", denied.Body.String())
	}
}
