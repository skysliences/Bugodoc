package server

import (
	"context"
	"log/slog"
	"mime"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lifei6671/plaindoc/apps/server/internal/logit"
	"github.com/lifei6671/plaindoc/apps/server/internal/storage"
	"golang.org/x/net/html"
)

func TestRouter_APIDocsPublicReference(t *testing.T) {
	database, err := storage.OpenDatabase(storage.OpenConfig{
		Driver: storage.DriverSQLite,
		DSN:    filepath.Join(t.TempDir(), "api-docs.sqlite"),
	})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := storage.MigrateUp(context.Background(), database.ORM, storage.DriverSQLite); err != nil {
		t.Fatalf("migrate database: %v", err)
	}
	router := NewRouter(testConfig(), logit.NewLogger(slog.LevelError), database.ORM)

	page := serveAPIDocsTestRequest(router, httptest.NewRequest(http.MethodGet, "/api-docs", nil))
	document := parseAPIDocsTestHTML(t, page)
	if !strings.Contains(page.Body.String(), "API 文档") {
		t.Fatal("expected the API docs heading in the public response")
	}

	registered := map[string]bool{}
	for _, route := range router.Routes() {
		if strings.HasPrefix(route.Path, "/api/v1/") {
			registered[route.Method+" "+route.Path] = true
		}
	}
	if len(registered) == 0 {
		t.Fatal("no document API routes registered")
	}
	seen := map[string]bool{}
	anchors := map[string]bool{}
	var anchorLinks []string
	assets := map[string]string{}
	walkAPIDocsTestNodes(document, func(node *html.Node) {
		if node.Type != html.ElementNode {
			return
		}
		if id := apiDocsTestAttr(node, "id"); id != "" {
			if anchors[id] {
				t.Errorf("duplicate page anchor %s", id)
			}
			anchors[id] = true
		}
		switch node.Data {
		case "a":
			if href := apiDocsTestAttr(node, "href"); strings.HasPrefix(href, "#") && href != "#" {
				anchorLinks = append(anchorLinks, href[1:])
			}
		case "link":
			if href := apiDocsTestAttr(node, "href"); strings.SplitN(href, "?", 2)[0] == "/assets/api-docs.css" {
				assets["css"] = href
			}
		case "script":
			if src := apiDocsTestAttr(node, "src"); strings.SplitN(src, "?", 2)[0] == "/assets/api-docs.js" {
				assets["js"] = src
			}
		case "details":
			checkAPIDocsTestEndpoint(t, node, registered, seen)
		}
	})
	for route := range registered {
		if !seen[route] {
			t.Errorf("missing documented route %s", route)
		}
	}
	if len(anchorLinks) == 0 {
		t.Error("expected in-page navigation anchors")
	}
	for _, anchor := range anchorLinks {
		if !anchors[anchor] {
			t.Errorf("navigation link references missing anchor #%s", anchor)
		}
	}
	for kind, expectedContent := range map[string]string{"css": ".api-docs-", "js": "data-api-"} {
		asset := assets[kind]
		if asset == "" {
			t.Errorf("the page does not reference its %s asset", kind)
			continue
		}
		response := serveAPIDocsTestRequest(router, httptest.NewRequest(http.MethodGet, asset, nil))
		mediaType, _, _ := mime.ParseMediaType(response.Header().Get("Content-Type"))
		isExpectedType := kind == "css" && mediaType == "text/css" ||
			kind == "js" && (mediaType == "text/javascript" || mediaType == "application/javascript")
		if response.Code != http.StatusOK || !isExpectedType || !strings.Contains(response.Body.String(), expectedContent) {
			t.Errorf("expected usable %s asset at %s, got status %d, content type %q", kind, asset, response.Code, mediaType)
		}
	}

	home := parseAPIDocsTestHTML(t, serveAPIDocsTestRequest(router, httptest.NewRequest(http.MethodGet, "/", nil)))
	linkFound := false
	walkAPIDocsTestNodes(home, func(node *html.Node) {
		if node.Type == html.ElementNode && node.Data == "a" && apiDocsTestAttr(node, "href") == "/api-docs" {
			linkFound = true
		}
	})
	if !linkFound {
		t.Error("the homepage does not link to the public API docs")
	}

	const privateTestMarker = "private-api-key-regression-marker"
	withHeader := httptest.NewRequest(http.MethodGet, "/api-docs", nil)
	withHeader.Header.Set("Authorization", "Bearer "+privateTestMarker)
	response := serveAPIDocsTestRequest(router, withHeader)
	if response.Code != http.StatusOK {
		t.Errorf("public reference rejected a request with an authorization header: %d", response.Code)
	}
	if strings.Contains(response.Body.String(), privateTestMarker) {
		t.Error("the docs page reflected the authorization header")
	}
}

func serveAPIDocsTestRequest(handler http.Handler, request *http.Request) *httptest.ResponseRecorder {
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func parseAPIDocsTestHTML(t *testing.T, response *httptest.ResponseRecorder) *html.Node {
	t.Helper()
	mediaType, _, _ := mime.ParseMediaType(response.Header().Get("Content-Type"))
	if response.Code != http.StatusOK || mediaType != "text/html" {
		t.Fatalf("expected public HTML response, got status %d, content type %q", response.Code, mediaType)
	}
	document, err := html.Parse(strings.NewReader(response.Body.String()))
	if err != nil {
		t.Fatalf("parse HTML response: %v", err)
	}
	return document
}

func checkAPIDocsTestEndpoint(t *testing.T, node *html.Node, registered, seen map[string]bool) {
	t.Helper()
	for _, attr := range node.Attr {
		if attr.Key != "data-api-endpoint" {
			continue
		}
		var paths []string
		walkAPIDocsTestNodes(node, func(child *html.Node) {
			if child.Type == html.ElementNode && child.Data == "code" && strings.Contains(" "+apiDocsTestAttr(child, "class")+" ", " api-docs-path ") {
				var path strings.Builder
				walkAPIDocsTestNodes(child, func(part *html.Node) {
					if part.Type == html.TextNode {
						path.WriteString(part.Data)
					}
				})
				paths = append(paths, strings.TrimSpace(path.String()))
			}
		})
		if len(paths) != 1 {
			t.Errorf("expected one route path per endpoint, got %v", paths)
			return
		}
		route := apiDocsTestAttr(node, "data-method") + " " + paths[0]
		if !registered[route] {
			t.Errorf("documented route is not registered: %s", route)
		}
		if seen[route] {
			t.Errorf("route documented twice: %s", route)
		}
		seen[route] = true
		return
	}
}

func apiDocsTestAttr(node *html.Node, key string) string {
	for _, attr := range node.Attr {
		if attr.Key == key {
			return attr.Val
		}
	}
	return ""
}

func walkAPIDocsTestNodes(node *html.Node, visit func(*html.Node)) {
	visit(node)
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		walkAPIDocsTestNodes(child, visit)
	}
}
