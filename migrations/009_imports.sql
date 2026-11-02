-- +goose Up
CREATE TABLE IF NOT EXISTS import_jobs (
    id              TEXT PRIMARY KEY,
    owner_id        TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    model_id        TEXT NOT NULL REFERENCES models(id) ON DELETE CASCADE,
    provider        TEXT NOT NULL,
    source_url      TEXT NOT NULL,
    external_id     TEXT NOT NULL,
    status          TEXT NOT NULL DEFAULT 'queued' CHECK (status IN ('queued','running','succeeded','failed','canceled')),
    stage           TEXT NOT NULL DEFAULT '',
    total_files     INTEGER NOT NULL DEFAULT 0,
    completed_files INTEGER NOT NULL DEFAULT 0,
    bytes_total     INTEGER NOT NULL DEFAULT 0,
    bytes_done      INTEGER NOT NULL DEFAULT 0,
    error_code      TEXT NOT NULL DEFAULT '',
    error_message   TEXT NOT NULL DEFAULT '',
    created_at      INTEGER NOT NULL,
    started_at      INTEGER,
    finished_at     INTEGER
);
CREATE INDEX IF NOT EXISTS idx_import_jobs_owner ON import_jobs(owner_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_import_jobs_model ON import_jobs(model_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_import_jobs_status ON import_jobs(status, created_at);

CREATE TABLE IF NOT EXISTS model_imports (
    model_id        TEXT PRIMARY KEY REFERENCES models(id) ON DELETE CASCADE,
    provider        TEXT NOT NULL,
    external_id     TEXT NOT NULL,
    source_url      TEXT NOT NULL,
    source_title    TEXT NOT NULL DEFAULT '',
    author_name     TEXT NOT NULL DEFAULT '',
    author_handle   TEXT NOT NULL DEFAULT '',
    author_url      TEXT NOT NULL DEFAULT '',
    license_raw     TEXT NOT NULL DEFAULT '',
    license_id      TEXT NOT NULL DEFAULT '',
    license_url     TEXT NOT NULL DEFAULT '',
    publish_allowed INTEGER NOT NULL DEFAULT 1,
    raw_metadata_json TEXT NOT NULL DEFAULT '{}',
    imported_by     TEXT REFERENCES users(id) ON DELETE SET NULL,
    imported_at     INTEGER NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_model_imports_source
    ON model_imports(provider, external_id, imported_by);

CREATE TABLE IF NOT EXISTS provider_credentials (
    user_id          TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    provider         TEXT NOT NULL,
    secret_ciphertext BLOB NOT NULL,
    secret_nonce     BLOB NOT NULL,
    key_version      INTEGER NOT NULL DEFAULT 1,
    last_verified_at INTEGER,
    invalid_at       INTEGER,
    created_at       INTEGER NOT NULL,
    updated_at       INTEGER NOT NULL,
    PRIMARY KEY (user_id, provider)
);

-- +goose Down
DROP TABLE IF EXISTS provider_credentials;
DROP TABLE IF EXISTS model_imports;
DROP TABLE IF EXISTS import_jobs;
