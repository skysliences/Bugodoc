-- This fails if keys holding only new scopes still exist.
ALTER TABLE document_api_keys
    DROP CONSTRAINT ck_document_api_keys_any_scope,
    DROP COLUMN can_read,
    DROP COLUMN can_manage,
    DROP COLUMN can_files,
    DROP COLUMN can_export,
    ADD CONSTRAINT ck_document_api_keys_scopes CHECK (can_create OR can_update);
