CREATE TABLE document_api_keys_with_scopes (
    api_key_id VARCHAR(26) NOT NULL PRIMARY KEY,
    token_hash CHAR(64) NOT NULL UNIQUE,
    user_id VARCHAR(26) NOT NULL REFERENCES users(user_id) ON DELETE CASCADE,
    name VARCHAR(64) NOT NULL,
    can_create BOOLEAN NOT NULL,
    can_update BOOLEAN NOT NULL,
    can_read BOOLEAN NOT NULL DEFAULT FALSE,
    can_manage BOOLEAN NOT NULL DEFAULT FALSE,
    can_files BOOLEAN NOT NULL DEFAULT FALSE,
    can_export BOOLEAN NOT NULL DEFAULT FALSE,
    mfa_generation BIGINT NOT NULL,
    created_at TIMESTAMP NOT NULL,
    last_used_at TIMESTAMP NULL,
    CONSTRAINT ck_document_api_keys_any_scope CHECK (
        can_create OR can_update OR can_read OR can_manage OR can_files OR can_export
    )
);

INSERT INTO document_api_keys_with_scopes (
    api_key_id, token_hash, user_id, name, can_create, can_update, mfa_generation, created_at, last_used_at
)
SELECT api_key_id, token_hash, user_id, name, can_create, can_update, mfa_generation, created_at, last_used_at
FROM document_api_keys;

DROP TABLE document_api_keys;
ALTER TABLE document_api_keys_with_scopes RENAME TO document_api_keys;
CREATE INDEX idx_document_api_keys_user_id ON document_api_keys (user_id);
