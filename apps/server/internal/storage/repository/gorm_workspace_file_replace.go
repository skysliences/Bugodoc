package repository

import (
	"context"
	"errors"
	"time"

	"github.com/lifei6671/plaindoc/apps/server/internal/storage/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type WorkspaceReplaceImportedFileParams struct {
	DocumentID         string
	NodeID             string
	SpaceID            string
	ActorUserID        string
	BaseContentVersion int
	NextVersion        int
	PasswordGeneration string
	CurrentAttachment  *models.DocumentAttachment
	Blob               *models.DocumentAttachmentBlob
	InsertBlob         bool
	PreviousRevision   *models.DocumentFileRevision
	Revision           *models.DocumentFileRevision
	UpdatedAt          time.Time
}

// ReplaceImportedDocumentFile updates the protected attachment and its revisions together.
func (r *gormWorkspaceRepository) ReplaceImportedDocumentFile(ctx context.Context, params WorkspaceReplaceImportedFileParams) (bool, error) {
	doc := models.DocumentColumns
	attachment := models.DocumentAttachmentColumns
	if params.CurrentAttachment == nil || params.Blob == nil || params.Revision == nil || params.PreviousRevision == nil {
		return false, errors.New("missing imported file replacement data")
	}
	saved := false
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		query := tx.Model(&models.Document{}).
			Where(doc.DocumentID+" = ?", params.DocumentID).
			Where(doc.ContentVersion+" = ?", params.BaseContentVersion)
		query = withWorkspacePasswordGeneration(tx, query, params.DocumentID, &params.PasswordGeneration)
		result := query.Updates(map[string]any{
			doc.Version: params.NextVersion, doc.ContentVersion: params.Revision.Version,
			doc.UpdatedByUserID: params.ActorUserID, doc.UpdatedAt: params.UpdatedAt,
		})
		if result.Error != nil || result.RowsAffected == 0 {
			return result.Error
		}
		if params.InsertBlob {
			if err := tx.Create(params.Blob).Error; err != nil {
				return err
			}
		}
		result = tx.Model(&models.DocumentAttachment{}).
			Where(attachment.AttachmentID+" = ?", params.DocumentID).
			Where(attachment.DocumentID+" = ?", params.DocumentID).
			Where(attachment.BlobID+" = ?", params.CurrentAttachment.BlobID).
			Where(attachment.Status+" = ?", models.EntityStatusActive).
			Updates(map[string]any{
				attachment.BlobID: params.Blob.BlobID, attachment.FileName: params.Revision.FileName,
				attachment.ObjectKey: params.Blob.ObjectKey, attachment.ObjectURL: params.Blob.ObjectURL,
				attachment.MimeType: params.Blob.MimeType, attachment.SizeBytes: params.Blob.SizeBytes,
				attachment.StorageProvider: params.Blob.StorageProvider, attachment.UpdatedAt: params.UpdatedAt,
				attachment.ContentHashAlgo: params.Blob.ContentHashAlgo, attachment.ContentHash: params.Blob.ContentHash,
			})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		revision := models.DocumentFileRevisionColumns
		if err := tx.Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: revision.DocumentID}, {Name: revision.Version}}, DoNothing: true,
		}).Create(params.PreviousRevision).Error; err != nil {
			return err
		}
		if err := tx.Create(params.Revision).Error; err != nil {
			return err
		}
		node := models.NodeColumns
		if err := tx.Model(&models.Node{}).Where(node.NodeID+" = ?", params.NodeID).
			Updates(map[string]any{node.UpdatedByUserID: params.ActorUserID, node.UpdatedAt: params.UpdatedAt}).Error; err != nil {
			return err
		}
		space := models.SpaceColumns
		if err := tx.Model(&models.Space{}).Where(space.SpaceID+" = ?", params.SpaceID).Update(space.UpdatedAt, params.UpdatedAt).Error; err != nil {
			return err
		}
		saved = true
		return nil
	})
	return saved && err == nil, err
}

func withWorkspacePasswordGeneration(tx, query *gorm.DB, documentID string, generation *string) *gorm.DB {
	if generation == nil {
		return query
	}
	doc := models.DocumentColumns
	query = query.Where(doc.Status+" = ?", models.EntityStatusActive).Where(doc.DeletedAt + " IS NULL")
	password := tx.Model(&models.DocumentPassword{}).Select("1").Where(models.DocumentPasswordColumns.DocumentID+" = ?", documentID)
	if *generation == "" {
		return query.Where("NOT EXISTS (?)", password)
	}
	return query.Where("EXISTS (?)", password.Where(models.DocumentPasswordColumns.Generation+" = ?", *generation))
}
