package repository

import (
	"context"
	"time"

	"github.com/lifei6671/plaindoc/apps/server/internal/storage/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// BackupConfigKey reserves a system config row for the backup service.
const BackupConfigKey = "backup"

type BackupRepository struct {
	db      *gorm.DB
	configs SystemConfigRepository
}

func NewBackupRepository(db *gorm.DB) *BackupRepository {
	return &BackupRepository{db: db, configs: NewGormSystemConfigRepository(db)}
}

func (r *BackupRepository) Load(ctx context.Context) (*models.SystemConfig, error) {
	return r.configs.GetByConfigKey(ctx, BackupConfigKey)
}

// Save updates the config and writes its audit entry in the same transaction.
func (r *BackupRepository) Save(
	ctx context.Context, current *models.SystemConfig, value string, audit *models.AuditLog,
) (bool, error) {
	var saved bool
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		now := time.Now().UTC()
		var actor *string
		if current != nil {
			actor = current.UpdatedByUserID
		}
		if audit != nil {
			actor = audit.ActorUserID
		}
		if current == nil {
			insert := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: models.SystemConfigColumns.ConfigKey}},
				DoNothing: true,
			}).Create(&models.SystemConfig{
				ConfigKey: BackupConfigKey, ConfigValueJSON: value, Version: 1,
				UpdatedByUserID: actor, CreatedAt: now, UpdatedAt: now,
			})
			if insert.Error != nil {
				return insert.Error
			}
			saved = insert.RowsAffected == 1
		} else {
			var err error
			saved, err = NewGormSystemConfigRepository(tx).UpdateByVersion(ctx, UpdateSystemConfigByVersionParams{
				ConfigKey: BackupConfigKey, ConfigValueJSON: value, UpdatedByUserID: actor,
				ExpectedVersion: current.Version, NextVersion: current.Version + 1, UpdatedAt: now,
			})
			if err != nil {
				return err
			}
		}
		if saved && audit != nil {
			return NewGormAuditLogRepository(tx).Create(ctx, audit)
		}
		return nil
	})
	return saved && err == nil, err
}
