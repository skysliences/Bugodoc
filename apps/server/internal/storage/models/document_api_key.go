package models

import "time"

// DocumentAPIKey stores the digest and permissions of a personal document API key.
type DocumentAPIKey struct {
	APIKeyID      string     `gorm:"column:api_key_id;primaryKey"`
	TokenHash     string     `gorm:"column:token_hash" json:"-"`
	UserID        string     `gorm:"column:user_id"`
	Name          string     `gorm:"column:name"`
	CanCreate     bool       `gorm:"column:can_create"`
	CanUpdate     bool       `gorm:"column:can_update"`
	CanRead       bool       `gorm:"column:can_read"`
	CanManage     bool       `gorm:"column:can_manage"`
	CanFiles      bool       `gorm:"column:can_files"`
	CanExport     bool       `gorm:"column:can_export"`
	MFAGeneration int64      `gorm:"column:mfa_generation" json:"-"`
	CreatedAt     time.Time  `gorm:"column:created_at"`
	LastUsedAt    *time.Time `gorm:"column:last_used_at"`
}

func (DocumentAPIKey) TableName() string { return "document_api_keys" }

var DocumentAPIKeyColumns = struct {
	APIKeyID      string
	TokenHash     string
	UserID        string
	Name          string
	CanCreate     string
	CanUpdate     string
	CanRead       string
	CanManage     string
	CanFiles      string
	CanExport     string
	MFAGeneration string
	CreatedAt     string
	LastUsedAt    string
}{
	APIKeyID:      "api_key_id",
	TokenHash:     "token_hash",
	UserID:        "user_id",
	Name:          "name",
	CanCreate:     "can_create",
	CanUpdate:     "can_update",
	CanRead:       "can_read",
	CanManage:     "can_manage",
	CanFiles:      "can_files",
	CanExport:     "can_export",
	MFAGeneration: "mfa_generation",
	CreatedAt:     "created_at",
	LastUsedAt:    "last_used_at",
}
