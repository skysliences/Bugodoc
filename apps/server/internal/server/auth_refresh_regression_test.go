package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/lifei6671/plaindoc/apps/server/internal/server/response"
	"github.com/lifei6671/plaindoc/apps/server/internal/storage/models"
)

func TestRouter_AuthRefreshWithBothSessionCookies(t *testing.T) {
	database, serve := setupAuthTestRouter(t)
	t.Cleanup(func() { _ = database.Close() })

	register := httptest.NewRequest(http.MethodPost, "/api/auth/register", strings.NewReader(
		`{"email":"cookie-refresh@example.com","password":"123456","name":"Cookie Refresh User"}`,
	))
	register.Header.Set("Content-Type", "application/json")
	registered, _ := completeTestMFASetup(t, serve, register)
	previousAccess := extractCookieByName(t, registered, "accessToken")
	previousRefresh := extractCookieByName(t, registered, "refreshToken")

	refresh := httptest.NewRequest(http.MethodPost, "/api/auth/refresh", nil)
	refresh.AddCookie(previousAccess)
	refresh.AddCookie(previousRefresh)
	refreshed := serve(refresh)
	if code := decodeJSONResultCode(t, refreshed.Body.Bytes()); refreshed.Code != http.StatusOK || code != 0 {
		t.Fatalf("expected cookie-only refresh to succeed with both session cookies, HTTP %d, code %d", refreshed.Code, code)
	}
	if !strings.Contains(refreshed.Header().Get("Cache-Control"), "no-store") {
		t.Fatal("expected a response containing rotated tokens to be non-cacheable")
	}

	currentAccess := extractCookieByName(t, refreshed, "accessToken")
	currentRefresh := extractCookieByName(t, refreshed, "refreshToken")
	if currentAccess.Value == previousAccess.Value || currentRefresh.Value == previousRefresh.Value {
		t.Fatal("expected successful refresh to rotate both cookies")
	}
	payload := decodeJSONResultData[struct {
		User struct {
			ID string `json:"id"`
		} `json:"user"`
		Token        string `json:"token"`
		RefreshToken string `json:"refreshToken"`
	}](t, refreshed.Body.Bytes())
	if payload.User.ID == "" || payload.Token != currentAccess.Value || payload.RefreshToken != currentRefresh.Value {
		t.Fatal("expected renewed cookies to match the regular session response")
	}
	for _, cookie := range []*http.Cookie{currentAccess, currentRefresh} {
		if cookie.Value == "" || !cookie.HttpOnly || cookie.Path != "/" || cookie.MaxAge <= 0 {
			t.Fatalf("expected %s to remain a persistent HttpOnly cookie at the root path", cookie.Name)
		}
	}

	var sessions []models.UserSession
	if err := database.ORM.Where(models.UserSessionColumns.UserID+" = ?", payload.User.ID).Find(&sessions).Error; err != nil {
		t.Fatalf("load rotated session records: %v", err)
	}
	if len(sessions) != 2 {
		t.Fatalf("expected exactly two session records after rotation, got %d", len(sessions))
	}
	prior, active := sessions[0], sessions[1]
	if prior.RevokedAt == nil {
		prior, active = active, prior
	}
	if prior.RevokedAt == nil || active.RevokedAt != nil || prior.ReplacedBySessionID == nil || *prior.ReplacedBySessionID != active.SessionID {
		t.Fatal("expected rotation to revoke the prior session and identify its active replacement")
	}

	replay := httptest.NewRequest(http.MethodPost, "/api/auth/refresh", nil)
	replay.AddCookie(currentAccess)
	replay.AddCookie(previousRefresh)
	rejected := serve(replay)
	if code := decodeJSONResultCode(t, rejected.Body.Bytes()); rejected.Code != http.StatusForbidden || code != response.ResolveErrorCode(response.CodeUnauthorized) {
		t.Fatalf("expected the already rotated refresh token to be rejected, HTTP %d, code %d", rejected.Code, code)
	}
	if len(rejected.Result().Cookies()) != 0 {
		t.Fatal("expected replay rejection to leave the current browser cookies intact")
	}
	explicitReplay := httptest.NewRequest(http.MethodPost, "/api/auth/refresh", nil)
	explicitReplay.Header.Set("Authorization", "Bearer "+previousRefresh.Value)
	explicitReplay.AddCookie(currentAccess)
	explicitReplay.AddCookie(currentRefresh)
	if rejected := serve(explicitReplay); rejected.Code != http.StatusForbidden {
		t.Fatalf("expected rejected explicit refresh not to fall back to a valid cookie, HTTP %d", rejected.Code)
	}

	me := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
	me.AddCookie(currentAccess)
	current := serve(me)
	if code := decodeJSONResultCode(t, current.Body.Bytes()); current.Code != http.StatusOK || code != 0 {
		t.Fatalf("expected the rotated access cookie to remain usable, HTTP %d, code %d", current.Code, code)
	}
	if !strings.Contains(current.Header().Get("Cache-Control"), "no-store") {
		t.Fatal("expected a response containing an access token to be non-cacheable")
	}
}

func TestRouter_AuthRefreshMissingCredentialIgnoresAccessCookie(t *testing.T) {
	database, serve := setupAuthTestRouter(t)
	t.Cleanup(func() { _ = database.Close() })
	request := httptest.NewRequest(http.MethodPost, "/api/auth/refresh", nil)
	request.AddCookie(&http.Cookie{Name: "accessToken", Value: "expired-access-cookie"})
	recorder := serve(request)
	if code := decodeJSONResultCode(t, recorder.Body.Bytes()); recorder.Code != http.StatusForbidden || code != response.ResolveErrorCode(response.CodeUnauthorized) {
		t.Fatalf("expected missing refresh credential response, HTTP %d, code %d", recorder.Code, code)
	}
	payload := decodeJSONResultData[struct {
		Reason string `json:"reason"`
	}](t, recorder.Body.Bytes())
	if payload.Reason != "missing_refresh_token" {
		t.Fatalf("expected a structured missing refresh credential reason, got %q", payload.Reason)
	}
	if !strings.Contains(recorder.Header().Get("Cache-Control"), "no-store") {
		t.Fatal("expected refresh errors to be non-cacheable")
	}
}

func TestRouter_AuthLogoutRevokesRefreshWithoutValidAccessCookie(t *testing.T) {
	for _, route := range []struct {
		name   string
		path   string
		status int
	}{
		{name: "api", path: "/api/auth/logout", status: http.StatusOK},
		{name: "browser", path: "/logout", status: http.StatusSeeOther},
	} {
		for _, accessMode := range []string{"missing", "expired"} {
			t.Run(route.name+"/"+accessMode, func(t *testing.T) {
				database, serve := setupAuthTestRouter(t)
				t.Cleanup(func() { _ = database.Close() })
				register := httptest.NewRequest(http.MethodPost, "/api/auth/register", strings.NewReader(
					`{"email":"logout-refresh@example.com","password":"123456","name":"Logout Refresh User"}`,
				))
				register.Header.Set("Content-Type", "application/json")
				registered, _ := completeTestMFASetup(t, serve, register)
				accessCookie := extractCookieByName(t, registered, "accessToken")
				refreshCookie := extractCookieByName(t, registered, "refreshToken")

				logout := httptest.NewRequest(http.MethodPost, route.path, nil)
				logout.AddCookie(refreshCookie)
				if accessMode == "expired" {
					logout.AddCookie(expireTestAccessCookie(t, accessCookie))
				}
				loggedOut := serve(logout)
				if loggedOut.Code != route.status {
					t.Fatalf("expected logout HTTP %d, got %d", route.status, loggedOut.Code)
				}
				assertSessionCookiesCleared(t, loggedOut)

				replay := httptest.NewRequest(http.MethodPost, "/api/auth/refresh", nil)
				replay.Header.Set("X-Refresh-Token", refreshCookie.Value)
				refreshResult := serve(replay)
				if code := decodeJSONResultCode(t, refreshResult.Body.Bytes()); refreshResult.Code != http.StatusForbidden || code != response.ResolveErrorCode(response.CodeUnauthorized) {
					t.Fatalf("expected logout to revoke the saved refresh credential, HTTP %d, code %d", refreshResult.Code, code)
				}

				me := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
				me.Header.Set("Authorization", "Bearer "+accessCookie.Value)
				meResult := serve(me)
				if code := decodeJSONResultCode(t, meResult.Body.Bytes()); meResult.Code != http.StatusForbidden || code != response.ResolveErrorCode(response.CodeUnauthorized) {
					t.Fatalf("expected revoked access credential not to restore login, HTTP %d, code %d", meResult.Code, code)
				}
			})
		}
	}
}

func expireTestAccessCookie(t *testing.T, cookie *http.Cookie) *http.Cookie {
	t.Helper()
	secret := []byte(testConfig().JWT.Secret)
	claims := jwt.MapClaims{}
	if _, err := jwt.ParseWithClaims(cookie.Value, claims, func(_ *jwt.Token) (any, error) {
		return secret, nil
	}, jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()})); err != nil {
		t.Fatalf("validate access test fixture: %v", err)
	}
	now := time.Now()
	claims["iat"] = now.Add(-time.Hour).Unix()
	claims["nbf"] = claims["iat"]
	claims["exp"] = now.Add(-time.Minute).Unix()
	value, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(secret)
	if err != nil {
		t.Fatalf("sign expired test credential: %v", err)
	}
	expired := *cookie
	expired.Value = value
	return &expired
}
