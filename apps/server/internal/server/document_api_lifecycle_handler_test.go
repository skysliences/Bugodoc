package server

import (
	"bytes"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/lifei6671/plaindoc/apps/server/internal/storage/models"
)

func TestRouter_DocumentAPIStructurePermissionsAndLockedDeletion(t *testing.T) {
	database, serve := setupAuthTestRouter(t)
	t.Cleanup(func() { _ = database.Close() })
	client := documentAPITestClient{serve: serve}
	ownerID, _, session := registerAccessUser(t, serve, "document-api-tree@example.test")
	const spaceID = "api-tree-space"
	seedSpaceForWorkspaceCreateNode(t, database, ownerID, spaceID, "member")
	_, manage := client.newKey(t, session, "Manage", `["documents:manage"]`)
	_, create := client.newKey(t, session, "Create", `["documents:create"]`)
	const spacePath = "/api/v1/spaces/" + spaceID
	client.call(t, http.MethodPost, spacePath+"/folders", create, `{"title":"Project"}`, http.StatusForbidden)
	rootResponse := client.call(t, http.MethodPost, spacePath+"/folders", manage, `{"title":"Project"}`, http.StatusCreated)
	root := decodeJSONResultData[documentAPITestResult](t, rootResponse.Body.Bytes())
	if root.NodeID == "" || root.DocID != "" {
		t.Fatalf("expected a folder node ID only: %+v", root)
	}
	subResponse := client.call(t, http.MethodPost, spacePath+"/folders", manage,
		fmt.Sprintf(`{"title":"Subfolder","parentId":%q}`, root.NodeID), http.StatusCreated)
	sub := decodeJSONResultData[documentAPITestResult](t, subResponse.Body.Bytes())
	rootPath := "/api/v1/nodes/" + root.NodeID
	subPath := "/api/v1/nodes/" + sub.NodeID
	client.call(t, http.MethodPatch, rootPath, manage, fmt.Sprintf(`{"parentId":%q}`, sub.NodeID), http.StatusBadRequest)
	client.call(t, http.MethodPatch, subPath, manage, `{"title":"Renamed","parentId":null,"sort":0}`, http.StatusOK)
	var node models.Node
	if err := database.ORM.Where(models.NodeColumns.NodeID+" = ?", sub.NodeID).Take(&node).Error; err != nil {
		t.Fatal(err)
	}
	if node.ParentNodeID != nil || node.Title != "Renamed" || node.Sort != 0 {
		t.Fatalf("unexpected patched node: %+v", node)
	}
	client.call(t, http.MethodPost, subPath+"/move", manage,
		fmt.Sprintf(`{"targetParentId":%q,"targetIndex":0}`, root.NodeID), http.StatusOK)
	client.call(t, http.MethodDelete, rootPath, manage, "", http.StatusConflict)
	client.call(t, http.MethodDelete, rootPath+"?recursive=yes", manage, "", http.StatusBadRequest)
	created := client.call(t, http.MethodPost, spacePath+"/documents", create,
		fmt.Sprintf(`{"title":"Secret","parentId":%q,"contentMd":"body"}`, sub.NodeID), http.StatusCreated)
	doc := decodeJSONResultData[documentAPITestResult](t, created.Body.Bytes())
	client.call(t, http.MethodPut, "/api/docs/"+doc.DocID+"/lock", session, `{"password":"delete-password"}`, http.StatusOK)
	client.call(t, http.MethodDelete, rootPath+"?recursive=true", manage, "", http.StatusForbidden)
	leafPath := "/api/v1/nodes/" + doc.NodeID
	client.call(t, http.MethodDelete, leafPath, manage, "", http.StatusForbidden)
	leafRequest := httptest.NewRequest(http.MethodDelete, leafPath, nil)
	leafRequest.Header.Set("Authorization", "Bearer "+manage)
	leafRequest.Header.Set("X-Document-Password", "delete-password")
	client.check(t, leafRequest, http.StatusOK)
	client.call(t, http.MethodDelete, subPath, manage, "", http.StatusOK)
	client.call(t, http.MethodDelete, rootPath, manage, "", http.StatusOK)
}

func TestRouter_DocumentAPIImportsTextAndOriginalFiles(t *testing.T) {
	t.Chdir(t.TempDir())
	database, serve := setupAuthTestRouter(t)
	t.Cleanup(func() { _ = database.Close() })
	client := documentAPITestClient{serve: serve}
	ownerID, _, session := registerAccessUser(t, serve, "document-api-import@example.test")
	const spaceID = "api-import-space"
	seedSpaceForWorkspaceCreateNode(t, database, ownerID, spaceID, "member")
	_, manage := client.newKey(t, session, "Manage", `["documents:manage"]`)
	_, files := client.newKey(t, session, "Files", `["documents:files"]`)
	const spacePath = "/api/v1/spaces/" + spaceID
	created := client.call(t, http.MethodPost, spacePath+"/folders", manage, `{"title":"Uploads"}`, http.StatusCreated)
	folder := decodeJSONResultData[documentAPITestResult](t, created.Body.Bytes())
	const pdf = "%PDF-1.4\n"
	newImport := func(key, target string) *http.Request {
		t.Helper()
		var data bytes.Buffer
		writer := multipart.NewWriter(&data)
		if err := writer.WriteField("parentId", folder.NodeID); err != nil {
			t.Fatal(err)
		}
		if target != "" {
			if err := writer.WriteField("targetNodeId", target); err != nil {
				t.Fatal(err)
			}
		}
		for name, content := range map[string]string{"notes.md": "# notes", "manual.pdf": pdf} {
			part, err := writer.CreateFormFile("files", name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := part.Write([]byte(content)); err != nil {
				t.Fatal(err)
			}
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		request := httptest.NewRequest(http.MethodPost, spacePath+"/imports", &data)
		request.Header.Set("Authorization", "Bearer "+key)
		request.Header.Set("Content-Type", writer.FormDataContentType())
		return request
	}
	client.check(t, newImport(manage, ""), http.StatusForbidden)
	client.check(t, newImport(files, "wrong-parent"), http.StatusBadRequest)
	imported := client.check(t, newImport(files, ""), http.StatusOK)
	receipt := decodeJSONResultData[struct {
		SuccessCount int
		CreatedNodes []struct {
			DocumentID string `json:"documentId"`
			ParentID   string `json:"parentId"`
			Title      string
		}
	}](t, imported.Body.Bytes())
	if receipt.SuccessCount != 2 || len(receipt.CreatedNodes) != 2 {
		t.Fatalf("unexpected import receipt: %+v", receipt)
	}
	foundOriginal := false
	for _, node := range receipt.CreatedNodes {
		if node.ParentID != folder.NodeID || node.DocumentID == "" {
			t.Fatalf("import did not produce a document in the requested folder: %+v", node)
		}
		if node.Title == "manual.pdf" {
			assertWorkspaceImportedOriginal(t, database, node.DocumentID, node.Title, []byte(pdf))
			foundOriginal = true
		}
	}
	if !foundOriginal {
		t.Fatal("import receipt did not include the original PDF")
	}
}
