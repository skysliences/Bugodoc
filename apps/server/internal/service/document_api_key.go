package service

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"log/slog"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/lifei6671/plaindoc/apps/server/internal/storage/models"
	"github.com/lifei6671/plaindoc/apps/server/internal/storage/repository"
	"github.com/oklog/ulid/v2"
	"gorm.io/gorm"
)

type DocumentAPIKeyScope string

const (
	DocumentAPIKeyScopeCreate   DocumentAPIKeyScope = "documents:create"
	DocumentAPIKeyScopeUpdate   DocumentAPIKeyScope = "documents:update"
	DocumentAPIKeyScopeRead     DocumentAPIKeyScope = "documents:read"
	DocumentAPIKeyScopeManage   DocumentAPIKeyScope = "documents:manage"
	DocumentAPIKeyScopeFiles    DocumentAPIKeyScope = "documents:files"
	DocumentAPIKeyScopeExport   DocumentAPIKeyScope = "documents:export"
	documentAPIKeyPrefix                            = "bugodoc_"
	documentAPIKeySecretBytes                       = 32
	maxDocumentAPIKeyNameLength                     = 64
)

var documentAPIKeyScopes = [...]DocumentAPIKeyScope{
	DocumentAPIKeyScopeCreate,
	DocumentAPIKeyScopeUpdate,
	DocumentAPIKeyScopeRead,
	DocumentAPIKeyScopeManage,
	DocumentAPIKeyScopeFiles,
	DocumentAPIKeyScopeExport,
}

var (
	ErrDocumentAPIKeyInvalid     = errors.New("invalid document API key")
	ErrDocumentAPIKeyScopeDenied = errors.New("document API key scope denied")
	ErrDocumentAPIKeyName        = errors.New("invalid document API key name")
	ErrDocumentAPIKeyScopes      = errors.New("invalid document API key scopes")
	ErrDocumentAPIKeyNotFound    = errors.New("document API key not found")
)

type DocumentAPIKeySummary struct {
	ID         string                `json:"id"`
	Name       string                `json:"name"`
	Scopes     []DocumentAPIKeyScope `json:"scopes"`
	CreatedAt  time.Time             `json:"createdAt"`
	LastUsedAt *time.Time            `json:"lastUsedAt"`
}

type CreatedDocumentAPIKey struct {
	Key   DocumentAPIKeySummary `json:"key"`
	Token string                `json:"token"`
}

type DocumentAPIKeyService struct {
	repo repository.DocumentAPIKeyRepository
	auth *AuthService
}

func NewDocumentAPIKeyService(repo repository.DocumentAPIKeyRepository, auth *AuthService) *DocumentAPIKeyService {
	return &DocumentAPIKeyService{repo: repo, auth: auth}
}

func (s *DocumentAPIKeyService) List(ctx context.Context, accessToken string) ([]DocumentAPIKeySummary, error) {
	user, err := s.sessionUser(ctx, accessToken)
	if err != nil {
		return nil, err
	}
	keys, err := s.repo.List(ctx, user.UserID)
	if err != nil {
		return nil, err
	}
	summaries := make([]DocumentAPIKeySummary, 0, len(keys))
	for _, key := range keys {
		summaries = append(summaries, summarizeDocumentAPIKey(key))
	}
	return summaries, nil
}

func (s *DocumentAPIKeyService) Create(ctx context.Context, accessToken, name string, scopes []DocumentAPIKeyScope) (CreatedDocumentAPIKey, error) {
	user, err := s.sessionUser(ctx, accessToken)
	if err != nil {
		return CreatedDocumentAPIKey{}, err
	}
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > maxDocumentAPIKeyNameLength || strings.ContainsFunc(name, unicode.IsControl) {
		return CreatedDocumentAPIKey{}, ErrDocumentAPIKeyName
	}
	if len(scopes) == 0 || len(scopes) > len(documentAPIKeyScopes) {
		return CreatedDocumentAPIKey{}, ErrDocumentAPIKeyScopes
	}
	now := time.Now().UTC()
	key := models.DocumentAPIKey{
		APIKeyID:      ulid.Make().String(),
		UserID:        user.UserID,
		Name:          name,
		MFAGeneration: user.MFAGeneration,
		CreatedAt:     now,
	}
	for _, scope := range scopes {
		flag := documentAPIKeyScopeFlag(&key, scope)
		if flag == nil || *flag {
			return CreatedDocumentAPIKey{}, ErrDocumentAPIKeyScopes
		}
		*flag = true
	}
	var secret [documentAPIKeySecretBytes]byte
	// crypto/rand.Read fills the buffer from the system CSPRNG.
	rand.Read(secret[:])
	token := documentAPIKeyPrefix + base64.RawURLEncoding.EncodeToString(secret[:])
	key.TokenHash = hashToken(token)
	audit := documentAPIKeyAudit(ctx, user.UserID, key.APIKeyID, AdminAuditActionCreate, now)
	if err := s.repo.Create(ctx, &key, audit); err != nil {
		return CreatedDocumentAPIKey{}, err
	}
	return CreatedDocumentAPIKey{Key: summarizeDocumentAPIKey(key), Token: token}, nil
}

func (s *DocumentAPIKeyService) Revoke(ctx context.Context, accessToken, keyID string) error {
	user, err := s.sessionUser(ctx, accessToken)
	if err != nil {
		return err
	}
	if _, err := ulid.ParseStrict(keyID); err != nil {
		return ErrDocumentAPIKeyNotFound
	}
	audit := documentAPIKeyAudit(ctx, user.UserID, keyID, AdminAuditActionDelete, time.Now().UTC())
	removed, err := s.repo.Revoke(ctx, user.UserID, keyID, audit)
	if err != nil {
		return err
	}
	if !removed {
		return ErrDocumentAPIKeyNotFound
	}
	return nil
}

// Authorize returns the current owner for one permitted document operation.
func (s *DocumentAPIKeyService) Authorize(ctx context.Context, rawToken string, scope DocumentAPIKeyScope) (string, error) {
	secret, hasPrefix := strings.CutPrefix(rawToken, documentAPIKeyPrefix)
	if !hasPrefix || len(secret) != base64.RawURLEncoding.EncodedLen(documentAPIKeySecretBytes) {
		return "", ErrDocumentAPIKeyInvalid
	}
	key, err := s.repo.GetByHash(ctx, hashToken(rawToken))
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", ErrDocumentAPIKeyInvalid
	}
	if err != nil {
		return "", err
	}
	user, err := s.auth.userRepo.GetByUserID(ctx, key.UserID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", ErrDocumentAPIKeyInvalid
	}
	if err != nil {
		return "", err
	}
	if ensureAuthUserActive(user) != nil || user.TOTPSecret == "" || user.MFAGeneration != key.MFAGeneration {
		return "", ErrDocumentAPIKeyInvalid
	}
	if err := ensureAuthUserLoginIPAllowed(ctx, user); err != nil {
		return "", err
	}
	if flag := documentAPIKeyScopeFlag(key, scope); flag == nil || !*flag {
		return "", ErrDocumentAPIKeyScopeDenied
	}
	if err := s.repo.MarkUsed(ctx, key.APIKeyID, time.Now().UTC()); err != nil {
		slog.WarnContext(ctx, "failed to record document API key usage", "api_key_id", key.APIKeyID, "error", err)
	}
	return user.UserID, nil
}

func (s *DocumentAPIKeyService) sessionUser(ctx context.Context, accessToken string) (*models.User, error) {
	user, token, err := s.auth.accessTokenUser(ctx, accessToken)
	if err != nil {
		return nil, err
	}
	active, err := s.auth.userSessionRepo.IsActive(ctx, user.UserID, token.SessionID, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	if !active {
		return nil, ErrUnauthorized
	}
	return user, nil
}

func summarizeDocumentAPIKey(key models.DocumentAPIKey) DocumentAPIKeySummary {
	scopes := make([]DocumentAPIKeyScope, 0, len(documentAPIKeyScopes))
	for _, scope := range documentAPIKeyScopes {
		if flag := documentAPIKeyScopeFlag(&key, scope); flag != nil && *flag {
			scopes = append(scopes, scope)
		}
	}
	return DocumentAPIKeySummary{
		ID: key.APIKeyID, Name: key.Name, Scopes: scopes, CreatedAt: key.CreatedAt, LastUsedAt: key.LastUsedAt,
	}
}

func documentAPIKeyScopeFlag(key *models.DocumentAPIKey, scope DocumentAPIKeyScope) *bool {
	switch scope {
	case DocumentAPIKeyScopeCreate:
		return &key.CanCreate
	case DocumentAPIKeyScopeUpdate:
		return &key.CanUpdate
	case DocumentAPIKeyScopeRead:
		return &key.CanRead
	case DocumentAPIKeyScopeManage:
		return &key.CanManage
	case DocumentAPIKeyScopeFiles:
		return &key.CanFiles
	case DocumentAPIKeyScopeExport:
		return &key.CanExport
	default:
		return nil
	}
}

func documentAPIKeyAudit(ctx context.Context, userID, keyID string, action AdminAuditAction, now time.Time) *models.AuditLog {
	return &models.AuditLog{
		ActorUserID: &userID,
		Module:      string(AdminAuditModuleUser),
		Action:      string(action),
		TargetType:  "document_api_key",
		TargetID:    keyID,
		Summary:     string(action) + " document API key",
		DetailJSON:  "{}",
		RequestID:   adminAuditRequestIDFromContext(ctx),
		CreatedAt:   now,
	}
}
