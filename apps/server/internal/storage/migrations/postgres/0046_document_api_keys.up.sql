CREATE TABLE document_api_keys (
    api_key_id VARCHAR(26) NOT NULL PRIMARY KEY,
    token_hash CHAR(64) NOT NULL UNIQUE,
    user_id VARCHAR(26) NOT NULL REFERENCES users(user_id) ON DELETE CASCADE,
    name VARCHAR(64) NOT NULL,
    can_create BOOLEAN NOT NULL,
    can_update BOOLEAN NOT NULL,
    mfa_generation BIGINT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    last_used_at TIMESTAMPTZ NULL,
    CONSTRAINT ck_document_api_keys_scopes CHECK (can_create OR can_update)
);
CREATE INDEX idx_document_api_keys_user_id ON document_api_keys (user_id);
