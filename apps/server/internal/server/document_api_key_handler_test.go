package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/lifei6671/plaindoc/apps/server/internal/service"
	"github.com/lifei6671/plaindoc/apps/server/internal/storage/models"
	"github.com/lifei6671/plaindoc/apps/server/internal/storage/repository"
)

func TestRouter_DocumentAPIKeyRequiresActiveSessionAndAuditsLifecycle(t *testing.T) {
	database, serve := setupAuthTestRouter(t)
	t.Cleanup(func() { _ = database.Close() })
	client := documentAPITestClient{serve: serve}
	userID, _, session := registerAccessUser(t, serve, "document-api-key-audit@example.test")
	const body = `{"name":"Build automation","scopes":["documents:create"]}`
	form := httptest.NewRequest(http.MethodPost, documentAPIKeyTestPath, strings.NewReader(body))
	form.AddCookie(&http.Cookie{Name: "accessToken", Value: session})
	form.Header.Set("Content-Type", "text/plain")
	client.check(t, form, http.StatusBadRequest)

	summary, token := client.newKey(t, session, "Build automation", `["documents:create"]`)
	var key models.DocumentAPIKey
	if err := database.ORM.Where(models.DocumentAPIKeyColumns.APIKeyID+" = ?", summary.ID).Take(&key).Error; err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte(token))
	if key.TokenHash != hex.EncodeToString(digest[:]) || !strings.HasPrefix(token, "bugodoc_") {
		t.Fatal("database did not store the expected digest of the API key")
	}
	client.call(t, http.MethodDelete, documentAPIKeyTestPath+"/"+summary.ID, session, "", http.StatusOK)

	var audit []models.AuditLog
	if err := database.ORM.Where(models.AuditLogColumns.TargetType+" = ?", "document_api_key").
		Where(models.AuditLogColumns.TargetID+" = ?", summary.ID).
		Order(models.AuditLogColumns.ID).Find(&audit).Error; err != nil {
		t.Fatal(err)
	}
	if len(audit) != 2 || audit[0].Action != "create" || audit[1].Action != "delete" {
		t.Fatalf("expected create and revoke audit events, got %d records", len(audit))
	}
	for _, event := range audit {
		if event.ActorUserID == nil || *event.ActorUserID != userID || event.RequestID == "" || event.DetailJSON != "{}" {
			t.Fatal("expected audit metadata without API key secrets")
		}
	}

	client.call(t, http.MethodPost, "/api/auth/logout", session, "", http.StatusOK)
	client.call(t, http.MethodGet, documentAPIKeyTestPath, session, "", http.StatusForbidden)
	client.call(t, http.MethodPost, documentAPIKeyTestPath, session, body, http.StatusForbidden)
}

func TestRouter_DocumentAPIKeyScopesAreIndependent(t *testing.T) {
	database, serve := setupAuthTestRouter(t)
	t.Cleanup(func() { _ = database.Close() })
	client := documentAPITestClient{serve: serve}
	userID, _, session := registerAccessUser(t, serve, "api-key-scopes@example.test")
	auth := service.NewAuthService(
		repository.NewGormUserRepository(database.ORM), repository.NewGormUserSessionRepository(database.ORM),
		testConfig().JWT, repository.NewAuthMFARepository(database.ORM),
	)
	keys := service.NewDocumentAPIKeyService(repository.NewDocumentAPIKeyRepository(database.ORM), auth)
	scopes := []service.DocumentAPIKeyScope{
		service.DocumentAPIKeyScopeCreate,
		service.DocumentAPIKeyScopeUpdate,
		service.DocumentAPIKeyScopeRead,
		service.DocumentAPIKeyScopeManage,
		service.DocumentAPIKeyScopeFiles,
		service.DocumentAPIKeyScopeExport,
	}
	for _, scope := range scopes {
		t.Run(string(scope), func(t *testing.T) {
			summary, token := client.newKey(t, session, string(scope), fmt.Sprintf(`[%q]`, scope))
			if !slices.Equal(summary.Scopes, []string{string(scope)}) {
				t.Fatalf("expected only %q in key summary, got %v", scope, summary.Scopes)
			}
			for _, requested := range scopes {
				actor, err := keys.Authorize(context.Background(), token, requested)
				if requested == scope {
					if err != nil || actor != userID {
						t.Fatalf("granted scope %q denied: %v", requested, err)
					}
				} else if !errors.Is(err, service.ErrDocumentAPIKeyScopeDenied) || actor != "" {
					t.Fatalf("expected denied scope %q for a %q key: %v", requested, scope, err)
				}
			}
		})
	}
	client.call(t, http.MethodPost, documentAPIKeyTestPath, session,
		`{"name":"Duplicate","scopes":["documents:read","documents:read"]}`, http.StatusBadRequest)
}
