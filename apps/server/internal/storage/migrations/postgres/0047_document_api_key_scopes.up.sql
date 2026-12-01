ALTER TABLE document_api_keys
    ADD COLUMN can_read BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN can_manage BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN can_files BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN can_export BOOLEAN NOT NULL DEFAULT FALSE,
    DROP CONSTRAINT ck_document_api_keys_scopes,
    ADD CONSTRAINT ck_document_api_keys_any_scope CHECK (
        can_create OR can_update OR can_read OR can_manage OR can_files OR can_export
    );
