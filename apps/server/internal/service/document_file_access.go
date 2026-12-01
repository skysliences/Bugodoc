package service

import "context"

// AuthorizeDocumentFileWrite applies the regular edit ACL to an uploaded file.
func (s *VisibilityService) AuthorizeDocumentFileWrite(ctx context.Context, documentID, userID string) error {
	if userID == "" {
		return ErrViewerLoginRequired
	}
	info, err := s.getActiveDocument(ctx, documentID)
	if err != nil {
		return err
	}
	return s.authorizeDocumentWriteAccess(ctx, info, userID)
}
