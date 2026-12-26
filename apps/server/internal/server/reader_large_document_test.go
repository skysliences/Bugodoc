package server

import (
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRouter_LargeMarkdownCreatedByAPIStaysReadableAndExportable(t *testing.T) {
	database, serve := setupAuthTestRouter(t)
	t.Cleanup(func() { _ = database.Close() })
	ownerID, _, session := registerAccessUser(t, serve, "large-reader@example.test")
	const spaceID = "large-markdown-space"
	seedSpaceForWorkspaceCreateNode(t, database, ownerID, spaceID, "member")
	client := documentAPITestClient{serve: serve}
	_, token := client.newKey(t, session, "Uploader", `["documents:create"]`)
	source := "# First heading\n\n" + strings.Repeat("测试正文 **加粗**，包含连续换行。\n下一行。\n\n", 24000) +
		"\n## Last heading\n\n![Image](/example.png)\n\n[Untrusted](javascript:alert%281%29)\n"
	createBody, err := json.Marshal(map[string]string{"title": "Large Markdown", "contentMd": source})
	if err != nil {
		t.Fatal(err)
	}
	created := client.call(t, http.MethodPost, "/api/v1/spaces/"+spaceID+"/documents", token, string(createBody), http.StatusCreated)
	doc := decodeJSONResultData[documentAPITestResult](t, created.Body.Bytes())
	path := "/r/" + spaceID + "/" + doc.DocID

	request := httptest.NewRequest(http.MethodGet, path, nil)
	request.AddCookie(&http.Cookie{Name: "accessToken", Value: session})
	request.Header.Set("Accept-Encoding", "br, gzip")
	page := serve(request)
	if page.Code != http.StatusOK || page.Header().Get("Content-Encoding") != "gzip" ||
		!strings.Contains(strings.Join(page.Header().Values("Vary"), ","), "Accept-Encoding") {
		t.Fatalf("expected a compressed private reader page, got %d %v", page.Code, page.Header())
	}
	compressed, err := gzip.NewReader(page.Body)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(compressed)
	_ = compressed.Close()
	if err != nil {
		t.Fatal(err)
	}
	html := string(raw)
	for _, fragment := range []string{"<h1>First heading</h1>", "<strong>加粗</strong>", "<h2>Last heading</h2>", `loading="lazy"`, `"contentMd":""`} {
		if !strings.Contains(html, fragment) {
			t.Errorf("reader is missing %q", fragment)
		}
	}
	if strings.Contains(html, `href="javascript:`) {
		t.Fatal("fast renderer emitted an executable link")
	}
	denied := serve(httptest.NewRequest(http.MethodGet, path, nil))
	if denied.Code == http.StatusOK || strings.Contains(denied.Body.String(), "Last heading") {
		t.Fatal("unauthenticated reader received the private body")
	}

	exportPath := "/api/reader/spaces/" + spaceID + "/docs/" + doc.DocID + "/export-access?format=markdown"
	export := client.call(t, http.MethodPost, exportPath, session, "", http.StatusOK)
	data := decodeJSONResultData[struct{ ContentMD string }](t, export.Body.Bytes())
	if data.ContentMD != source {
		t.Fatalf("exported source size %d, want %d exact bytes", len(data.ContentMD), len(source))
	}
}
