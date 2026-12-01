package server

import (
	"bytes"
	"fmt"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/lifei6671/plaindoc/apps/server/internal/server/response"
	"github.com/lifei6671/plaindoc/apps/server/internal/storage/models"
)

func TestRouter_DocumentAPISourceReplacementAndHistory(t *testing.T) {
	t.Chdir(t.TempDir())
	database, serve := setupAuthTestRouter(t)
	t.Cleanup(func() { _ = database.Close() })
	// The PDF render worker writes to the same in-memory database as the lock requests.
	database.SQL.SetMaxOpenConns(1)
	client := documentAPITestClient{serve: serve}
	ownerID, _, session := registerAccessUser(t, serve, "api-source-owner@example.test")
	readerID, readerEmail, readerSession := registerAccessUser(t, serve, "api-source-reader@example.test")
	const spaceID = "api-source-space"
	seedSpaceForWorkspaceCreateNode(t, database, ownerID, spaceID, "member")
	seedOnlyOfficeEnabledConfig(t, database)
	_, files := client.newKey(t, session, "Files", `["documents:files"]`)
	_, read := client.newKey(t, session, "Read", `["documents:read"]`)
	_, export := client.newKey(t, session, "Export", `["documents:export"]`)
	_, reader := client.newKey(t, readerSession, "Reader", `["documents:files","documents:export"]`)
	client.call(t, http.MethodPut, "/api/spaces/"+spaceID+"/members", session,
		fmt.Sprintf(`{"email":%q,"role":"reader"}`, readerEmail), http.StatusOK)

	for _, example := range []struct {
		name, nextName string
		original, next []byte
		format         models.DocumentFormat
		kind           models.ImportedFileKind
		mimeType       string
	}{
		{"slides.pptx", "updated.pptx", []byte{0, 255, 'P', '1'}, []byte{0, 255, 'P', '2'}, "", models.ImportedFileKindUnsupported, "application/octet-stream"},
		{"report.pdf", "updated.pdf", []byte("%PDF-1.4\n%%EOF\n"), []byte("%PDF-1.7\n%%EOF\n"), models.DocumentFormatPDF, "", "application/pdf"},
	} {
		t.Run(example.name, func(t *testing.T) {
			body, contentType := buildWorkspaceImportMultipartBody(t, "", map[string][]byte{example.name: example.original})
			importRequest := newDocumentAPIFileRequest(http.MethodPost, "/api/v1/spaces/"+spaceID+"/imports", files, "", body)
			importRequest.Header.Set("Content-Type", contentType)
			imported := client.check(t, importRequest, http.StatusOK)
			result := decodeJSONResultData[struct {
				CreatedNodes []struct {
					DocumentID       string
					Format           models.DocumentFormat
					ImportedFileKind models.ImportedFileKind
				}
			}](t, imported.Body.Bytes())
			if len(result.CreatedNodes) != 1 || result.CreatedNodes[0].DocumentID == "" ||
				result.CreatedNodes[0].Format != example.format || result.CreatedNodes[0].ImportedFileKind != example.kind {
				t.Fatalf("unexpected import receipt: %s", imported.Body.String())
			}
			docID := result.CreatedNodes[0].DocumentID
			path := "/api/v1/documents/" + docID
			replace := func(key, password string, version int, fileName string, want int) *httptest.ResponseRecorder {
				t.Helper()
				body, mediaType := buildDocumentAPIFileMultipartBody(t, version, fileName, example.next)
				req := newDocumentAPIFileRequest(http.MethodPut, path+"/source", key, password, body)
				req.Header.Set("Content-Type", mediaType)
				return client.check(t, req, want)
			}
			downloadPath := path + "/download"
			client.call(t, http.MethodGet, downloadPath, files, "", http.StatusForbidden)
			assertDocumentAPIDownload(t, serve, downloadPath, export, example.name, example.mimeType, example.original)
			replace(read, "", 1, example.nextName, http.StatusForbidden)
			replace(reader, "", 1, example.nextName, http.StatusForbidden)
			replace(files, "", 1, "incorrect-type.xlsx", http.StatusBadRequest)
			lockPath := "/api/docs/" + docID + "/lock"
			client.call(t, http.MethodPut, lockPath, session, `{"password":"source-password"}`, http.StatusOK)
			locked := replace(files, "", 1, example.nextName, http.StatusForbidden)
			if decodeJSONResultCode(t, locked.Body.Bytes()) != response.ResolveErrorCode(response.CodeDocumentPasswordRequired) {
				t.Fatalf("expected source replacement to require the document password: %s", locked.Body.String())
			}
			client.call(t, http.MethodGet, downloadPath, export, "", http.StatusForbidden)
			client.call(t, http.MethodGet, path+"/revisions", read, "", http.StatusForbidden)
			changed := replace(files, "source-password", 1, example.nextName, http.StatusOK)
			updated := decodeJSONResultData[struct {
				DocID, FileName, UpdatedAt string
				Version, ContentVersion    int
			}](t, changed.Body.Bytes())
			if updated.DocID != docID || updated.FileName != example.nextName || updated.Version != 2 ||
				updated.ContentVersion != 2 || updated.UpdatedAt == "" || strings.Contains(changed.Body.String(), "blobId") {
				t.Fatalf("unexpected replacement response: %s", changed.Body.String())
			}
			client.call(t, http.MethodPut, lockPath, session, `{"password":null}`, http.StatusOK)
			stale := replace(files, "", 1, example.nextName, http.StatusConflict)
			conflict := decodeJSONResultData[map[string]int](t, stale.Body.Bytes())
			if len(conflict) != 1 || conflict["currentContentVersion"] != 2 {
				t.Fatalf("expected conflict to expose only currentContentVersion: %s", stale.Body.String())
			}
			assertDocumentAPIDownload(t, serve, downloadPath, export, example.nextName, example.mimeType, example.next)

			client.call(t, http.MethodGet, path+"/revisions", files, "", http.StatusForbidden)
			page := client.call(t, http.MethodGet, path+"/revisions?page=1&pageSize=2", read, "", http.StatusOK)
			revisions := decodeJSONResultData[struct {
				Items []struct {
					ID, FileName         string
					Version, BaseVersion int
				}
				Page, PageSize int
			}](t, page.Body.Bytes())
			if revisions.Page != 1 || revisions.PageSize != 2 || len(revisions.Items) != 2 ||
				revisions.Items[0].Version != 2 || revisions.Items[0].BaseVersion != 1 || revisions.Items[0].FileName != example.nextName ||
				revisions.Items[1].Version != 1 || revisions.Items[1].FileName != example.name {
				t.Fatalf("expected original and replacement revisions: %s", page.Body.String())
			}
			first := path + "/revisions/" + revisions.Items[1].ID
			detail := client.call(t, http.MethodGet, first, read, "", http.StatusOK)
			metadata := decodeJSONResultData[struct {
				File *struct{ FileName, MimeType string }
			}](t, detail.Body.Bytes())
			if metadata.File == nil || metadata.File.FileName != example.name || strings.Contains(detail.Body.String(), "blobId") ||
				strings.Contains(detail.Body.String(), "contentMd") {
				t.Fatalf("unexpected revision metadata: %s", detail.Body.String())
			}
			client.call(t, http.MethodGet, first+"/download", read, "", http.StatusForbidden)
			assertDocumentAPIDownload(t, serve, first+"/download", export, example.name, example.mimeType, example.original)
			client.call(t, http.MethodPost, first+"/restore-source", read, `{"baseContentVersion":2}`, http.StatusForbidden)
			client.call(t, http.MethodPost, first+"/restore-source", files, `{"baseContentVersion":2}`, http.StatusOK)
			assertDocumentAPIDownload(t, serve, downloadPath, export, example.name, example.mimeType, example.original)

			client.call(t, http.MethodPut, "/api/docs/"+docID+"/permissions/"+readerID, session,
				`{"exportDenied":true}`, http.StatusOK)
			client.call(t, http.MethodGet, downloadPath, reader, "", http.StatusForbidden)
		})
	}
	_, create := client.newKey(t, session, "Create", `["documents:create"]`)
	created := client.call(t, http.MethodPost, "/api/v1/spaces/"+spaceID+"/documents", create, `{"title":"Markdown"}`, http.StatusCreated)
	markdownID := decodeJSONResultData[documentAPITestResult](t, created.Body.Bytes()).DocID
	body, contentType := buildDocumentAPIFileMultipartBody(t, 1, "wrong.md", []byte("text"))
	request := newDocumentAPIFileRequest(http.MethodPut, "/api/v1/documents/"+markdownID+"/source", files, "", body)
	request.Header.Set("Content-Type", contentType)
	client.check(t, request, http.StatusBadRequest)
}

func TestRouter_DocumentAPIAttachmentScopesAndSoftDelete(t *testing.T) {
	t.Chdir(t.TempDir())
	database, serve := setupAuthTestRouter(t)
	t.Cleanup(func() { _ = database.Close() })
	client := documentAPITestClient{serve: serve}
	ownerID, _, session := registerAccessUser(t, serve, "api-attachment@example.test")
	const spaceID = "api-attachment-space"
	seedSpaceForWorkspaceCreateNode(t, database, ownerID, spaceID, "public")
	_, create := client.newKey(t, session, "Create", `["documents:create"]`)
	_, files := client.newKey(t, session, "Files", `["documents:files"]`)
	_, read := client.newKey(t, session, "Read", `["documents:read"]`)
	_, export := client.newKey(t, session, "Export", `["documents:export"]`)
	created := client.call(t, http.MethodPost, "/api/v1/spaces/"+spaceID+"/documents", create, `{"title":"Attachment host"}`, http.StatusCreated)
	docID := decodeJSONResultData[documentAPITestResult](t, created.Body.Bytes()).DocID
	path := "/api/v1/documents/" + docID + "/attachments"
	const fileName, content = "notes.txt", "attached text\n"
	upload := func(token string, want int) *httptest.ResponseRecorder {
		t.Helper()
		body, mediaType := buildDocumentAPIFileMultipartBody(t, 0, fileName, []byte(content))
		request := newDocumentAPIFileRequest(http.MethodPost, path, token, "", body)
		request.Header.Set("Content-Type", mediaType)
		return client.check(t, request, want)
	}
	upload(read, http.StatusForbidden)
	response := upload(files, http.StatusOK)
	type attachment struct {
		AttachmentID, FileName, PublicDownloadURL, MimeType string
		RequiresAuthDownload                                bool
	}
	createdAttachment := decodeJSONResultData[attachment](t, response.Body.Bytes())
	if createdAttachment.AttachmentID == "" || createdAttachment.FileName != fileName ||
		createdAttachment.PublicDownloadURL != "" || !createdAttachment.RequiresAuthDownload {
		t.Fatalf("expected attachment metadata without a public link: %s", response.Body.String())
	}
	client.call(t, http.MethodGet, path, files, "", http.StatusForbidden)
	listed := client.call(t, http.MethodGet, path, read, "", http.StatusOK)
	list := decodeJSONResultData[struct{ Items []attachment }](t, listed.Body.Bytes())
	if len(list.Items) != 1 || list.Items[0].AttachmentID != createdAttachment.AttachmentID || list.Items[0].PublicDownloadURL != "" {
		t.Fatalf("unexpected attachment list: %s", listed.Body.String())
	}
	download := path + "/" + createdAttachment.AttachmentID + "/download"
	client.call(t, http.MethodGet, download, read, "", http.StatusForbidden)
	assertDocumentAPIDownload(t, serve, download, export, fileName, createdAttachment.MimeType, []byte(content))
	client.call(t, http.MethodDelete, path+"/"+createdAttachment.AttachmentID+"?physicalDelete=true", files, "", http.StatusOK)
	var deleted models.DocumentAttachment
	if err := database.ORM.Take(&deleted, models.DocumentAttachmentColumns.AttachmentID+" = ?", createdAttachment.AttachmentID).Error; err != nil ||
		deleted.Status != models.EntityStatusDeleted {
		t.Fatalf("expected the API to delete the attachment logically: %v", err)
	}
	client.call(t, http.MethodGet, download, export, "", http.StatusNotFound)
}

func newDocumentAPIFileRequest(method, path, key, password string, body *bytes.Buffer) *http.Request {
	request := httptest.NewRequest(method, path, body)
	request.Header.Set("Authorization", "Bearer "+key)
	if password != "" {
		request.Header.Set("X-Document-Password", password)
	}
	return request
}

func buildDocumentAPIFileMultipartBody(t *testing.T, version int, fileName string, content []byte) (*bytes.Buffer, string) {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if version > 0 {
		if err := writer.WriteField("baseContentVersion", fmt.Sprint(version)); err != nil {
			t.Fatal(err)
		}
	}
	part, err := writer.CreateFormFile("file", fileName)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return &body, writer.FormDataContentType()
}

func assertDocumentAPIDownload(t *testing.T, serve func(*http.Request) *httptest.ResponseRecorder, path, token, fileName, mimeType string, content []byte) {
	t.Helper()
	request := newDocumentAPIFileRequest(http.MethodGet, path, token, "", &bytes.Buffer{})
	record := serve(request)
	disposition, fields, err := mime.ParseMediaType(record.Header().Get("Content-Disposition"))
	if record.Code != http.StatusOK || err != nil || disposition != "attachment" || fields["filename"] != fileName ||
		record.Header().Get("Content-Type") != mimeType || !bytes.Equal(record.Body.Bytes(), content) {
		t.Fatalf("unexpected download: HTTP %d, headers=%v content=%q", record.Code, record.Header(), record.Body.Bytes())
	}
}
