package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/lifei6671/plaindoc/apps/server/internal/service"
	"github.com/lifei6671/plaindoc/apps/server/internal/storage/models"
	"github.com/lifei6671/plaindoc/apps/server/internal/storage/repository"
	"github.com/oklog/ulid/v2"
	"golang.org/x/crypto/bcrypt"
)

func TestRouter_BrowserNavigationRenewsExpiredSession(t *testing.T) {
	database, serve := setupAuthTestRouter(t)
	t.Cleanup(func() { _ = database.Close() })

	register := httptest.NewRequest(http.MethodPost, "/api/auth/register", strings.NewReader(
		`{"email":"ssr-renewal@example.com","password":"123456","name":"SSR Renewal"}`,
	))
	register.Header.Set("Content-Type", "application/json")
	registered, _ := completeTestMFASetup(t, serve, register)
	account := decodeJSONResultData[struct {
		User struct {
			ID string `json:"id"`
		} `json:"user"`
	}](t, registered.Body.Bytes())
	oldAccess := expireBrowserAccessCookie(t, extractCookieByName(t, registered, "accessToken"))
	oldRefresh := extractCookieByName(t, registered, "refreshToken")

	const (
		spaceID = "session-renewal-space"
		nodeID  = "session-renewal-node"
		docID   = "session-renewal-document"
		secret  = "browser-renewal-password"
		content = "protected-content-after-ssr-renewal"
	)
	seedSpaceAndDocumentForAccess(t, database, account.User.ID, spaceID, nodeID, docID, "member", "member")
	if err := database.ORM.Model(&models.Document{}).Where(models.DocumentColumns.DocumentID+" = ?", docID).
		Update(models.DocumentColumns.ContentMD, content).Error; err != nil {
		t.Fatal(err)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(secret), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	if err := repository.NewGormDocumentPasswordRepository(database.ORM).Set(context.Background(), &models.DocumentPassword{
		DocumentID: docID, PasswordHash: string(hash), Generation: ulid.Make().String(),
	}); err != nil {
		t.Fatal(err)
	}

	readerPath := "/r/" + spaceID + "/" + docID
	makePageRequest := func(path string, cookies ...*http.Cookie) *http.Request {
		request := httptest.NewRequest(http.MethodGet, "https://browser.example.test"+path, nil)
		for _, cookie := range cookies {
			request.AddCookie(cookie)
		}
		return request
	}

	for _, test := range []struct {
		name   string
		path   string
		header string
		value  string
	}{
		{name: "speculative navigation", path: "/", header: "Sec-Purpose", value: "prefetch;prerender"},
		{name: "non-navigation fetch", path: readerPath, header: "Sec-Fetch-Mode", value: "cors"},
		{name: "explicit bearer", path: readerPath, header: "Authorization", value: "Bearer invalid-token"},
		{name: "JSON API", path: "/api/docs/" + docID},
		{name: "public API reference", path: "/api-docs"},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := makePageRequest(test.path, oldAccess, oldRefresh)
			if test.header != "" {
				request.Header.Set(test.header, test.value)
			}
			result := serve(request)
			if len(result.Result().Cookies()) != 0 || strings.Contains(result.Body.String(), content) {
				t.Fatal("a request outside normal SSR navigation renewed the session or disclosed protected content")
			}
			if test.path == "/" && !strings.Contains(result.Header().Get("Cache-Control"), "no-store") {
				t.Fatal("a prefetch with a refresh cookie could cache an anonymous page")
			}
		})
	}

	navigation := makePageRequest(readerPath, oldAccess, oldRefresh)
	navigation.Header.Set("Sec-Fetch-Mode", "navigate")
	gate := serve(navigation)
	if gate.Code != http.StatusOK || !strings.Contains(gate.Body.String(), "文档查看密码") ||
		strings.Contains(gate.Body.String(), content) || !strings.Contains(gate.Header().Get("Cache-Control"), "no-store") {
		t.Fatalf("expected expired session to resume up to the private document password gate, status=%d", gate.Code)
	}
	newAccess := extractCookieByName(t, gate, "accessToken")
	newRefresh := extractCookieByName(t, gate, "refreshToken")
	for _, cookie := range []*http.Cookie{newAccess, newRefresh} {
		if !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteLaxMode || cookie.Path != "/" || cookie.MaxAge <= 0 {
			t.Fatalf("renewed %s lost the browser session cookie settings", cookie.Name)
		}
	}
	if newRefresh.Value == oldRefresh.Value || strings.Contains(gate.Body.String(), newRefresh.Value) {
		t.Fatal("expected a rotated token confined to the HttpOnly cookie")
	}

	form := url.Values{"password": {secret}}.Encode()
	unlock := httptest.NewRequest(http.MethodPost, "https://browser.example.test"+readerPath+"/unlock", strings.NewReader(form))
	unlock.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	unlock.AddCookie(newAccess)
	unlocked := serve(unlock)
	if unlocked.Code != http.StatusSeeOther {
		t.Fatalf("expected renewed access cookie to work for the password submission, status=%d", unlocked.Code)
	}
	grant := extractCookieByName(t, unlocked, service.DocumentUnlockCookieName(docID))
	page := serve(makePageRequest(readerPath, newAccess, newRefresh, grant))
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), content) || len(page.Result().Cookies()) != 0 {
		t.Fatalf("expected private document after unlock without rotating fresh cookies, status=%d", page.Code)
	}

	replayed := serve(makePageRequest(readerPath, oldAccess, oldRefresh, grant))
	if replayed.Code != http.StatusForbidden || strings.Contains(replayed.Body.String(), content) || len(replayed.Result().Cookies()) != 0 {
		t.Fatalf("expected the retired refresh token to be denied without changing cookies, status=%d", replayed.Code)
	}

	logout := httptest.NewRequest(http.MethodPost, "https://browser.example.test/logout", nil)
	logout.AddCookie(newRefresh)
	loggedOut := serve(logout)
	if loggedOut.Code != http.StatusSeeOther || loggedOut.Header().Get("Location") != "/" {
		t.Fatalf("expected cookie-only logout to return home, status=%d", loggedOut.Code)
	}
	for _, name := range []string{"accessToken", "refreshToken"} {
		cookie := extractCookieByName(t, loggedOut, name)
		if cookie.MaxAge != -1 || cookie.Value != "" {
			t.Fatalf("logout did not clear %s", name)
		}
	}
	afterLogout := serve(makePageRequest(readerPath, newRefresh, grant))
	if afterLogout.Code != http.StatusForbidden || strings.Contains(afterLogout.Body.String(), content) || len(afterLogout.Result().Cookies()) != 0 {
		t.Fatalf("server resumed a logged-out browser session, status=%d", afterLogout.Code)
	}
}

func expireBrowserAccessCookie(t *testing.T, cookie *http.Cookie) *http.Cookie {
	t.Helper()
	claims := jwt.MapClaims{}
	if _, _, err := jwt.NewParser().ParseUnverified(cookie.Value, claims); err != nil {
		t.Fatalf("decode test access token: %v", err)
	}
	now := time.Now()
	issued := now.Add(-2 * time.Minute).Unix()
	claims["iat"], claims["nbf"], claims["exp"] = issued, issued, now.Add(-time.Minute).Unix()
	value, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(testConfig().JWT.Secret))
	if err != nil {
		t.Fatalf("sign expired test access token: %v", err)
	}
	expired := *cookie
	expired.Value = value
	return &expired
}
