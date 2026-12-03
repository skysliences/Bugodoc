package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/lifei6671/plaindoc/apps/server/internal/server/response"
	"github.com/lifei6671/plaindoc/apps/server/internal/service"
	"github.com/lifei6671/plaindoc/apps/server/internal/storage/models"
	"github.com/lifei6671/plaindoc/apps/server/internal/storage/repository"
)

func TestRouter_BackupSettingsPermissionsAndCredentials(t *testing.T) {
	db, serve := setupAuthTestRouter(t)
	t.Cleanup(func() { _ = db.Close() })
	spaceAdmin, _, spaceToken := registerAccessUser(t, serve, "backup-space@example.com")
	platformAdmin, _, platformToken := registerAccessUser(t, serve, "backup-platform@example.com")
	grantAdminRole(t, db, spaceAdmin, "space_admin")
	grantAdminRole(t, db, platformAdmin, "platform_admin")

	request := func(method, path, token, body string) *http.Request {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		return req
	}
	if rec := serve(request(http.MethodGet, "/api/admin/backup", spaceToken, "")); rec.Code != http.StatusForbidden {
		t.Fatalf("space admin GET status = %d", rec.Code)
	}
	me := serve(request(http.MethodGet, "/api/admin/me", platformToken, ""))
	if me.Code != http.StatusOK || !strings.Contains(me.Body.String(), `"canManageBackups":true`) {
		t.Fatalf("platform backup capability missing: %s", me.Body.String())
	}

	body := `{"enabled":true,"time":"03:30","timeZone":"Asia/Shanghai","destination":{"channel":"ctfile","sessionToken":"test-ctfile-session-token"}}`
	makeUpdate := func() *http.Request { return request(http.MethodPut, "/api/admin/backup", platformToken, body) }
	if rec := serve(makeUpdate()); decodeJSONResultCode(t, rec.Body.Bytes()) != response.ResolveErrorCode(response.CodeOperationTokenRequired) {
		t.Fatal("backup update accepted without an operation token")
	}
	wrong := makeUpdate()
	attachAdminOperationToken(t, serve, wrong, platformToken, "backup.run", "backup", "backup")
	if rec := serve(wrong); decodeJSONResultCode(t, rec.Body.Bytes()) != response.ResolveErrorCode(response.CodeOperationTokenScopeMismatch) {
		t.Fatal("backup update accepted a token scoped to manual run")
	}
	update := makeUpdate()
	attachAdminOperationToken(t, serve, update, platformToken, "backup.update", "backup", "backup")
	rec := serve(update)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "test-ctfile-session-token") {
		t.Fatalf("update returned HTTP %d", rec.Code)
	}
	result := decodeJSONResultData[service.BackupSettings](t, rec.Body.Bytes())
	if !result.Enabled || !result.Destination.SecretConfigured || result.NextRunAt == nil {
		t.Fatalf("unexpected backup settings: %+v", result)
	}

	saved, err := repository.NewBackupRepository(db.ORM).Load(t.Context())
	if err != nil || strings.Contains(saved.ConfigValueJSON, "test-ctfile-session-token") {
		t.Fatalf("backup credentials were not stored securely: %v", err)
	}
	list := serve(request(http.MethodGet, "/api/admin/system-configs", platformToken, ""))
	if list.Code != http.StatusOK || strings.Contains(list.Body.String(), "sealedCredentials") {
		t.Fatal("generic system configuration endpoint exposed the internal backup config")
	}
	var audits int64
	if err := db.ORM.Model(&models.AuditLog{}).Where("target_type = ?", "backup").Count(&audits).Error; err != nil || audits != 1 {
		t.Fatalf("expected one backup audit entry, got %d: %v", audits, err)
	}
}
