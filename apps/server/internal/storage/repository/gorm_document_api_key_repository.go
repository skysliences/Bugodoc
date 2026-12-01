package repository

import (
	"context"
	"time"

	"github.com/lifei6671/plaindoc/apps/server/internal/storage/models"
	"gorm.io/gorm"
)

type DocumentAPIKeyRepository interface {
	List(ctx context.Context, userID string) ([]models.DocumentAPIKey, error)
	GetByHash(ctx context.Context, hash string) (*models.DocumentAPIKey, error)
	Create(ctx context.Context, key *models.DocumentAPIKey, audit *models.AuditLog) error
	Revoke(ctx context.Context, userID, keyID string, audit *models.AuditLog) (bool, error)
	MarkUsed(ctx context.Context, keyID string, usedAt time.Time) error
}

type gormDocumentAPIKeyRepository struct {
	db *gorm.DB
}

func NewDocumentAPIKeyRepository(db *gorm.DB) DocumentAPIKeyRepository {
	return &gormDocumentAPIKeyRepository{db: db}
}

func (r *gormDocumentAPIKeyRepository) List(ctx context.Context, userID string) ([]models.DocumentAPIKey, error) {
	columns := models.DocumentAPIKeyColumns
	keys := make([]models.DocumentAPIKey, 0)
	err := r.db.WithContext(ctx).
		Omit(columns.TokenHash).
		Where(columns.UserID+" = ?", userID).
		Order(columns.CreatedAt + " DESC").
		Order(columns.APIKeyID + " DESC").
		Find(&keys).Error
	return keys, err
}

func (r *gormDocumentAPIKeyRepository) GetByHash(ctx context.Context, hash string) (*models.DocumentAPIKey, error) {
	var key models.DocumentAPIKey
	err := r.db.WithContext(ctx).
		Where(models.DocumentAPIKeyColumns.TokenHash+" = ?", hash).
		Take(&key).Error
	return &key, err
}

func (r *gormDocumentAPIKeyRepository) Create(ctx context.Context, key *models.DocumentAPIKey, audit *models.AuditLog) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(key).Error; err != nil {
			return err
		}
		return tx.Create(audit).Error
	})
}

func (r *gormDocumentAPIKeyRepository) Revoke(ctx context.Context, userID, keyID string, audit *models.AuditLog) (bool, error) {
	columns := models.DocumentAPIKeyColumns
	removed := false
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Where(columns.APIKeyID+" = ?", keyID).
			Where(columns.UserID+" = ?", userID).
			Delete(&models.DocumentAPIKey{})
		if result.Error != nil || result.RowsAffected == 0 {
			return result.Error
		}
		removed = true
		return tx.Create(audit).Error
	})
	return removed, err
}

func (r *gormDocumentAPIKeyRepository) MarkUsed(ctx context.Context, keyID string, usedAt time.Time) error {
	columns := models.DocumentAPIKeyColumns
	return r.db.WithContext(ctx).Model(&models.DocumentAPIKey{}).
		Where(columns.APIKeyID+" = ?", keyID).
		Where("("+columns.LastUsedAt+" IS NULL OR "+columns.LastUsedAt+" < ?)", usedAt).
		UpdateColumn(columns.LastUsedAt, usedAt).Error
}
