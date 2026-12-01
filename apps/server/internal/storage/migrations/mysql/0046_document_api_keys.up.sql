CREATE TABLE document_api_keys (
    api_key_id VARCHAR(26) NOT NULL PRIMARY KEY,
    token_hash CHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL UNIQUE,
    user_id VARCHAR(26) NOT NULL,
    name VARCHAR(64) NOT NULL,
    can_create BOOLEAN NOT NULL,
    can_update BOOLEAN NOT NULL,
    mfa_generation BIGINT NOT NULL,
    created_at DATETIME(3) NOT NULL,
    last_used_at DATETIME(3) NULL,
    CONSTRAINT ck_document_api_keys_scopes CHECK (can_create OR can_update),
    CONSTRAINT fk_document_api_keys_user_id FOREIGN KEY (user_id) REFERENCES users(user_id) ON DELETE CASCADE,
    KEY idx_document_api_keys_user_id (user_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
