package handler

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/lifei6671/plaindoc/apps/server/internal/config"
	"github.com/lifei6671/plaindoc/apps/server/internal/service"
)

const browserViewerSessionKey = "browser_viewer_session"

// RenewBrowserNavigationSession restores a browser session for SSR page routes only.
func RenewBrowserNavigationSession(auth *service.AuthService, jwtConfig config.JWTConfig) gin.HandlerFunc {
	return func(c *gin.Context) {
		if auth == nil || c.Request.Method != http.MethodGet || c.GetHeader("Authorization") != "" {
			c.Next()
			return
		}
		accessToken, hasAccess := bearerTokenFromRequest(c)
		refreshToken, hasRefresh := refreshTokenFromCookie(c)
		if !hasAccess && !hasRefresh {
			c.Next()
			return
		}

		applyReaderBrowserCacheHeaders(c)
		// Record the anonymous result so the renderer does not retry an invalid access cookie.
		c.Set(browserViewerSessionKey, nil)
		if hasAccess {
			session, err := auth.CheckSession(c.Request.Context(), accessToken)
			if err == nil {
				c.Set(browserViewerSessionKey, session)
			}
			if !errors.Is(err, service.ErrUnauthorized) {
				c.Next()
				return
			}
		}
		mode := c.GetHeader("Sec-Fetch-Mode")
		if !hasRefresh || isSpeculativeBrowserRequest(c) || (mode != "" && mode != "navigate") {
			c.Next()
			return
		}

		// The rotation transaction accepts the current refresh token exactly once.
		// A concurrent request that lost the rotation must not expire newer cookies.
		if session, err := auth.Refresh(c.Request.Context(), refreshToken); err == nil {
			writeBrowserSessionCookies(c, session.Token, session.RefreshToken, jwtConfig.AccessTokenTTL, jwtConfig.RefreshTokenTTL)
			c.Set(browserViewerSessionKey, session)
		}
		c.Next()
	}
}

func isSpeculativeBrowserRequest(c *gin.Context) bool {
	purpose := strings.ToLower(c.GetHeader("Sec-Purpose") + " " + c.GetHeader("Purpose"))
	return strings.Contains(purpose, "prefetch") || strings.Contains(purpose, "prerender")
}

func resolveBrowserViewerSession(c *gin.Context, auth *service.AuthService) (service.AuthSession, bool) {
	if value, ok := c.Get(browserViewerSessionKey); ok {
		session, ok := value.(service.AuthSession)
		return session, ok
	}
	rawToken, ok := optionalAccessTokenFromRequest(c)
	if !ok {
		return service.AuthSession{}, false
	}
	session, err := auth.Me(c.Request.Context(), rawToken)
	return session, err == nil
}

func writeBrowserSessionCookies(c *gin.Context, accessToken, refreshToken string, accessTTL, refreshTTL time.Duration) {
	c.SetSameSite(http.SameSiteLaxMode)
	secure := requestUsesHTTPS(c)
	c.SetCookie(accessTokenCookieName, accessToken, max(int(accessTTL.Seconds()), 0), "/", "", secure, true)
	c.SetCookie(refreshTokenCookieName, refreshToken, max(int(refreshTTL.Seconds()), 0), "/", "", secure, true)
}
