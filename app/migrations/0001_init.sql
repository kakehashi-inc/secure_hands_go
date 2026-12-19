-- +goose Up
-- Complete schema of the application.
--
-- - Only syntax that SQLite 3.34.0 parses: no STRICT tables, generated
--   columns, unixepoch(), JSON operators or functions, IS DISTINCT FROM,
--   math functions, or RIGHT and FULL joins in triggers.
-- - Times are INTEGER UNIX seconds (UTC) given by the application. The only
--   time functions are in the initial storage_backends row and in the
--   triggers that queue objects in storage_garbage.
-- - Booleans are INTEGER 0 or 1. Hashes and MACs are 64 lowercase hex
--   characters. Link tokens are 26 characters of [a-z2-7].
-- - Triggers reject statements with RAISE(ABORT, '<reason>'); the reasons are
--   the Reason* constants of app/models.
-- - Statements that contain semicolons (the triggers) are wrapped in
--   StatementBegin/StatementEnd so that goose sends each one whole.

-- ---------------------------------------------------------------------------
-- Settings and state
-- ---------------------------------------------------------------------------

CREATE TABLE settings (
    key   TEXT NOT NULL PRIMARY KEY
          CHECK (length(key) BETWEEN 3 AND 64
                 AND key NOT GLOB '*[^a-z0-9_.]*'
                 AND key GLOB '?*.?*'
                 AND key NOT GLOB '*.*.*'),
    value TEXT NOT NULL CHECK (length(value) <= 65536)
) WITHOUT ROWID;

CREATE TABLE system_state (
    id                 INTEGER PRIMARY KEY CHECK (id = 1),
    settings_revision  INTEGER NOT NULL DEFAULT 0 CHECK (settings_revision >= 0),
    keyring_id         TEXT CHECK (keyring_id IS NULL
                                   OR (length(keyring_id) = 32 AND keyring_id NOT GLOB '*[^0-9a-f]*')),
    key_canary         BLOB,
    setup_completed_at INTEGER,
    CHECK (setup_completed_at IS NULL OR (keyring_id IS NOT NULL AND key_canary IS NOT NULL))
);

INSERT INTO system_state (id) VALUES (1);

-- ---------------------------------------------------------------------------
-- Users, groups and authentication
-- ---------------------------------------------------------------------------

CREATE TABLE users (
    id                      INTEGER PRIMARY KEY AUTOINCREMENT,
    email                   TEXT NOT NULL
                            CHECK (length(email) BETWEEN 3 AND 254
                                   AND email = lower(email)
                                   AND instr(email, '@') > 1),
    display_name            TEXT NOT NULL,
    password_hash           TEXT NOT NULL
                            CHECK (length(password_hash) <= 255 AND password_hash GLOB '$argon2id$*'),
    role                    TEXT NOT NULL CHECK (role IN ('admin', 'user')),
    language                TEXT NOT NULL
                            CHECK (language IN ('ja', 'en', 'zh-Hans', 'zh-Hant', 'ko', 'vi', 'fil', 'ne',
                                                'id', 'my', 'pt-BR', 'es', 'th', 'de', 'fr')),
    timezone                TEXT NOT NULL CHECK (length(timezone) BETWEEN 1 AND 64),
    theme                   TEXT NOT NULL DEFAULT 'auto' CHECK (theme IN ('auto', 'light', 'dark')),
    must_change_password    INTEGER NOT NULL DEFAULT 0 CHECK (must_change_password IN (0, 1)),
    totp_enabled            INTEGER NOT NULL DEFAULT 0 CHECK (totp_enabled IN (0, 1)),
    totp_secret_enc         BLOB,
    totp_last_step          INTEGER,
    totp_pending_secret_enc BLOB,
    totp_pending_expires_at INTEGER,
    quota_bytes             INTEGER CHECK (quota_bytes IS NULL OR quota_bytes >= 0),
    upload_last_values      TEXT NOT NULL DEFAULT '{}' CHECK (length(upload_last_values) <= 4096),
    list_preferences        TEXT NOT NULL DEFAULT '{}' CHECK (length(list_preferences) <= 4096),
    password_changed_at     INTEGER,
    last_login_at           INTEGER,
    last_seen_at            INTEGER,
    row_version             INTEGER NOT NULL DEFAULT 1 CHECK (row_version >= 1),
    created_at              INTEGER NOT NULL,
    updated_at              INTEGER NOT NULL,
    deleted_at              INTEGER,
    anonymized_at           INTEGER,
    CHECK (totp_enabled = 0 OR totp_secret_enc IS NOT NULL),
    CHECK ((totp_pending_secret_enc IS NULL) = (totp_pending_expires_at IS NULL)),
    CHECK (anonymized_at IS NULL OR deleted_at IS NOT NULL),
    CHECK ((anonymized_at IS NULL AND length(display_name) BETWEEN 1 AND 100)
           OR (anonymized_at IS NOT NULL AND display_name = ''))
);

CREATE UNIQUE INDEX uq_users_email_active ON users (email) WHERE deleted_at IS NULL;
CREATE INDEX idx_users_active_admins ON users (id) WHERE role = 'admin' AND deleted_at IS NULL;

CREATE TABLE user_permissions (
    user_id    INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    permission TEXT NOT NULL
               CHECK (permission IN ('shared.view', 'shared.manage', 'others.view', 'others.manage',
                                     'requests.create', 'api_keys.create', 'logs.view')),
    granted_at INTEGER NOT NULL,
    PRIMARY KEY (user_id, permission)
) WITHOUT ROWID;

CREATE TABLE groups (
    id                     INTEGER PRIMARY KEY AUTOINCREMENT,
    name                   TEXT NOT NULL
                           CHECK (length(name) BETWEEN 1 AND 64
                                  AND name GLOB '*[^0-9]*'
                                  AND instr(name, '@') = 0),
    name_fold              TEXT NOT NULL
                           CHECK (length(name_fold) BETWEEN 1 AND 256
                                  AND name_fold GLOB '*[^0-9]*'
                                  AND instr(name_fold, '@') = 0),
    description            TEXT NOT NULL DEFAULT '' CHECK (length(description) <= 500),
    e2e_rekey_suggested_at INTEGER,
    row_version            INTEGER NOT NULL DEFAULT 1 CHECK (row_version >= 1),
    created_at             INTEGER NOT NULL,
    updated_at             INTEGER NOT NULL,
    deleted_at             INTEGER
);

CREATE UNIQUE INDEX uq_groups_name_fold_active ON groups (name_fold) WHERE deleted_at IS NULL;

CREATE TABLE group_members (
    group_id         INTEGER NOT NULL REFERENCES groups (id) ON DELETE CASCADE,
    user_id          INTEGER NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
    added_by_user_id INTEGER REFERENCES users (id) ON DELETE RESTRICT,
    added_at         INTEGER NOT NULL,
    PRIMARY KEY (group_id, user_id)
) WITHOUT ROWID;

CREATE INDEX idx_group_members_user_id ON group_members (user_id);
CREATE INDEX idx_group_members_added_by_user_id ON group_members (added_by_user_id);

CREATE TABLE group_permissions (
    group_id   INTEGER NOT NULL REFERENCES groups (id) ON DELETE CASCADE,
    permission TEXT NOT NULL
               CHECK (permission IN ('shared.view', 'shared.manage', 'others.view', 'others.manage',
                                     'requests.create', 'api_keys.create', 'logs.view')),
    granted_at INTEGER NOT NULL,
    PRIMARY KEY (group_id, permission)
) WITHOUT ROWID;

CREATE TABLE site_logo (
    id                 INTEGER PRIMARY KEY CHECK (id = 1),
    content_type       TEXT NOT NULL CHECK (content_type IN ('image/png', 'image/webp')),
    data               BLOB NOT NULL CHECK (length(data) BETWEEN 1 AND 524288),
    sha256             TEXT NOT NULL CHECK (length(sha256) = 64 AND sha256 NOT GLOB '*[^0-9a-f]*'),
    width              INTEGER NOT NULL CHECK (width BETWEEN 1 AND 4096),
    height             INTEGER NOT NULL CHECK (height BETWEEN 1 AND 4096),
    updated_by_user_id INTEGER REFERENCES users (id) ON DELETE RESTRICT,
    updated_at         INTEGER NOT NULL
);

CREATE INDEX idx_site_logo_updated_by_user_id ON site_logo (updated_by_user_id);

CREATE TABLE user_totp_recovery_codes (
    id         INTEGER PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    code_hash  TEXT NOT NULL CHECK (length(code_hash) = 64 AND code_hash NOT GLOB '*[^0-9a-f]*'),
    created_at INTEGER NOT NULL,
    used_at    INTEGER,
    UNIQUE (user_id, code_hash)
);

CREATE TABLE sessions (
    id                     INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id                INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    token_hash             TEXT NOT NULL UNIQUE
                           CHECK (length(token_hash) = 64 AND token_hash NOT GLOB '*[^0-9a-f]*'),
    prev_token_hash        TEXT UNIQUE
                           CHECK (prev_token_hash IS NULL
                                  OR (length(prev_token_hash) = 64 AND prev_token_hash NOT GLOB '*[^0-9a-f]*')),
    prev_token_valid_until INTEGER,
    state                  TEXT NOT NULL
                           CHECK (state IN ('mfa_pending', 'totp_enrollment_required',
                                            'password_change_required', 'active')),
    csrf_secret            BLOB NOT NULL CHECK (length(csrf_secret) = 32),
    created_at             INTEGER NOT NULL,
    rotated_at             INTEGER NOT NULL,
    last_seen_at           INTEGER NOT NULL,
    idle_expires_at        INTEGER NOT NULL,
    absolute_expires_at    INTEGER NOT NULL,
    persistent             INTEGER NOT NULL DEFAULT 0 CHECK (persistent IN (0, 1)),
    reauth_at              INTEGER,
    failed_attempts        INTEGER NOT NULL DEFAULT 0 CHECK (failed_attempts BETWEEN 0 AND 5),
    ip                     TEXT CHECK (ip IS NULL OR length(ip) <= 45),
    user_agent             TEXT CHECK (user_agent IS NULL OR length(user_agent) <= 512),
    CHECK ((prev_token_hash IS NULL) = (prev_token_valid_until IS NULL)),
    CHECK (idle_expires_at <= absolute_expires_at)
);

CREATE INDEX idx_sessions_user_id ON sessions (user_id);
CREATE INDEX idx_sessions_idle_expires_at ON sessions (idle_expires_at);

CREATE TABLE password_reset_tokens (
    user_id         INTEGER PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    token_hash      TEXT NOT NULL UNIQUE
                    CHECK (length(token_hash) = 64 AND token_hash NOT GLOB '*[^0-9a-f]*'),
    failed_attempts INTEGER NOT NULL DEFAULT 0 CHECK (failed_attempts BETWEEN 0 AND 5),
    expires_at      INTEGER NOT NULL,
    created_at      INTEGER NOT NULL,
    CHECK (expires_at > created_at)
);

CREATE INDEX idx_password_reset_tokens_expires_at ON password_reset_tokens (expires_at);

CREATE TABLE email_change_requests (
    user_id         INTEGER PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    new_email       TEXT NOT NULL
                    CHECK (length(new_email) BETWEEN 3 AND 254
                           AND new_email = lower(new_email)
                           AND instr(new_email, '@') > 1),
    code_mac        TEXT NOT NULL CHECK (length(code_mac) = 64 AND code_mac NOT GLOB '*[^0-9a-f]*'),
    failed_attempts INTEGER NOT NULL DEFAULT 0 CHECK (failed_attempts BETWEEN 0 AND 4),
    expires_at      INTEGER NOT NULL,
    created_at      INTEGER NOT NULL,
    CHECK (expires_at > created_at)
);

CREATE INDEX idx_email_change_requests_expires_at ON email_change_requests (expires_at);

CREATE TABLE api_keys (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id      INTEGER NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
    name         TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    key_prefix   TEXT NOT NULL CHECK (length(key_prefix) = 12 AND key_prefix GLOB 'shk_*'),
    key_mac      TEXT NOT NULL UNIQUE CHECK (length(key_mac) = 64 AND key_mac NOT GLOB '*[^0-9a-f]*'),
    key_enc      BLOB,
    created_via  TEXT NOT NULL CHECK (created_via IN ('web', 'api', 'cli')),
    expires_at   INTEGER NOT NULL,
    last_used_at INTEGER,
    revoked_at   INTEGER,
    row_version  INTEGER NOT NULL DEFAULT 1 CHECK (row_version >= 1),
    created_at   INTEGER NOT NULL,
    CHECK (revoked_at IS NULL OR key_enc IS NULL)
);

CREATE INDEX idx_api_keys_user_id ON api_keys (user_id);
CREATE INDEX idx_api_keys_expires_at ON api_keys (expires_at);
CREATE INDEX idx_api_keys_revoked_at ON api_keys (revoked_at) WHERE revoked_at IS NOT NULL;

CREATE TABLE api_key_scopes (
    api_key_id INTEGER NOT NULL REFERENCES api_keys (id) ON DELETE CASCADE,
    scope      TEXT NOT NULL
               CHECK (scope IN ('files:read', 'files:write', 'files:delete',
                                'requests:read', 'requests:write',
                                'api_keys:read', 'api_keys:write',
                                'me:read', 'me:write',
                                'logs:read', 'logs:write',
                                'users:read', 'users:write',
                                'settings:read', 'settings:write')),
    PRIMARY KEY (api_key_id, scope)
) WITHOUT ROWID;

-- ---------------------------------------------------------------------------
-- Storage
-- ---------------------------------------------------------------------------

CREATE TABLE storage_backends (
    id               INTEGER PRIMARY KEY AUTOINCREMENT,
    kind             TEXT NOT NULL CHECK (kind IN ('local', 's3')),
    name             TEXT NOT NULL UNIQUE CHECK (length(name) BETWEEN 1 AND 64),
    location         TEXT NOT NULL DEFAULT '{}' CHECK (length(location) <= 4096),
    options          TEXT NOT NULL DEFAULT '{}' CHECK (length(options) <= 4096),
    secret_enc       BLOB,
    is_upload_target INTEGER NOT NULL DEFAULT 0 CHECK (is_upload_target IN (0, 1)),
    created_at       INTEGER NOT NULL,
    updated_at       INTEGER,
    UNIQUE (kind, location),
    CHECK (kind <> 'local' OR (secret_enc IS NULL AND location = '{}'))
);

CREATE UNIQUE INDEX uq_storage_backends_upload_target ON storage_backends (is_upload_target)
    WHERE is_upload_target = 1;

INSERT INTO storage_backends (id, kind, name, location, options, is_upload_target, created_at)
VALUES (1, 'local', 'local', '{}', '{}', 1, CAST(strftime('%s', 'now') AS INTEGER));

CREATE TABLE blobs (
    id                 INTEGER PRIMARY KEY AUTOINCREMENT,
    storage_backend_id INTEGER NOT NULL REFERENCES storage_backends (id) ON DELETE RESTRICT,
    object_key         TEXT NOT NULL CHECK (length(object_key) = 32 AND object_key NOT GLOB '*[^0-9a-f]*'),
    content_size       INTEGER NOT NULL CHECK (content_size >= 0),
    stored_size        INTEGER NOT NULL CHECK (stored_size >= 0),
    stored_digest      TEXT NOT NULL CHECK (length(stored_digest) = 64 AND stored_digest NOT GLOB '*[^0-9a-f]*'),
    digest_chunk_bytes INTEGER NOT NULL CHECK (digest_chunk_bytes >= 1),
    server_header      BLOB,
    kek_id             INTEGER,
    wrapped_dek        BLOB,
    e2e_header         BLOB,
    ref_count          INTEGER NOT NULL DEFAULT 0 CHECK (ref_count >= 0),
    created_at         INTEGER NOT NULL,
    UNIQUE (storage_backend_id, object_key),
    CHECK ((server_header IS NULL) = (kek_id IS NULL) AND (kek_id IS NULL) = (wrapped_dek IS NULL))
);

CREATE INDEX idx_blobs_plaintext ON blobs (id) WHERE server_header IS NULL;

CREATE TABLE storage_garbage (
    id                 INTEGER PRIMARY KEY AUTOINCREMENT,
    storage_backend_id INTEGER NOT NULL REFERENCES storage_backends (id) ON DELETE RESTRICT,
    object_key         TEXT NOT NULL CHECK (length(object_key) = 32 AND object_key NOT GLOB '*[^0-9a-f]*'),
    reason             TEXT NOT NULL CHECK (reason IN ('unreferenced', 'rewritten', 'incomplete_upload')),
    s3_upload_id       TEXT CHECK (s3_upload_id IS NULL OR length(s3_upload_id) BETWEEN 1 AND 1024),
    enqueued_at        INTEGER NOT NULL,
    not_before         INTEGER NOT NULL,
    attempts           INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    first_failed_at    INTEGER,
    last_error         TEXT CHECK (last_error IS NULL OR length(last_error) <= 500),
    UNIQUE (storage_backend_id, object_key),
    CHECK ((reason = 'incomplete_upload') = (s3_upload_id IS NOT NULL))
);

CREATE INDEX idx_storage_garbage_not_before ON storage_garbage (not_before);

-- ---------------------------------------------------------------------------
-- End-to-end encryption keys
-- ---------------------------------------------------------------------------

CREATE TABLE user_e2e_keys (
    id                   INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id              INTEGER NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
    version              INTEGER NOT NULL DEFAULT 1 CHECK (version >= 1),
    umk_by_passphrase    BLOB,
    umk_by_recovery      BLOB,
    ecdh_private_wrapped BLOB,
    passphrase_kdf       TEXT NOT NULL CHECK (length(passphrase_kdf) BETWEEN 2 AND 1024),
    ecdh_public_key      BLOB NOT NULL CHECK (length(ecdh_public_key) = 65),
    created_at           INTEGER NOT NULL,
    updated_at           INTEGER NOT NULL,
    revoked_at           INTEGER,
    CHECK (revoked_at IS NOT NULL
           OR (umk_by_passphrase IS NOT NULL AND umk_by_recovery IS NOT NULL
               AND ecdh_private_wrapped IS NOT NULL))
);

CREATE INDEX idx_user_e2e_keys_user_id ON user_e2e_keys (user_id);
CREATE UNIQUE INDEX uq_user_e2e_keys_active ON user_e2e_keys (user_id) WHERE revoked_at IS NULL;

-- prev_key_id has no ON DELETE action (NO ACTION): it is checked at the end of
-- the statement, so one DELETE can remove every generation of a group.
CREATE TABLE group_e2e_keys (
    id                   INTEGER PRIMARY KEY AUTOINCREMENT,
    group_id             INTEGER NOT NULL REFERENCES groups (id) ON DELETE RESTRICT,
    public_key           BLOB NOT NULL CHECK (length(public_key) = 65),
    prev_key_id          INTEGER REFERENCES group_e2e_keys (id),
    prev_private_wrapped BLOB CHECK (prev_private_wrapped IS NULL OR length(prev_private_wrapped) = 126),
    created_by_user_id   INTEGER NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
    created_at           INTEGER NOT NULL,
    retired_at           INTEGER,
    CHECK ((prev_key_id IS NULL) = (prev_private_wrapped IS NULL))
);

CREATE UNIQUE INDEX uq_group_e2e_keys_active ON group_e2e_keys (group_id) WHERE retired_at IS NULL;
CREATE INDEX idx_group_e2e_keys_group_id ON group_e2e_keys (group_id);
CREATE INDEX idx_group_e2e_keys_prev_key_id ON group_e2e_keys (prev_key_id);
CREATE INDEX idx_group_e2e_keys_created_by_user_id ON group_e2e_keys (created_by_user_id);

CREATE TABLE group_e2e_key_shares (
    group_e2e_key_id    INTEGER NOT NULL REFERENCES group_e2e_keys (id) ON DELETE CASCADE,
    user_id             INTEGER NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
    wrapped_by_user_id  INTEGER NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
    wrapped_private_key BLOB NOT NULL CHECK (length(wrapped_private_key) = 126),
    created_at          INTEGER NOT NULL,
    PRIMARY KEY (group_e2e_key_id, user_id)
) WITHOUT ROWID;

CREATE INDEX idx_group_e2e_key_shares_user_id ON group_e2e_key_shares (user_id);
CREATE INDEX idx_group_e2e_key_shares_wrapped_by_user_id ON group_e2e_key_shares (wrapped_by_user_id);

-- ---------------------------------------------------------------------------
-- File requests
-- ---------------------------------------------------------------------------

CREATE TABLE file_requests (
    id                     INTEGER PRIMARY KEY AUTOINCREMENT,
    request_token          TEXT NOT NULL UNIQUE
                           CHECK (length(request_token) = 26 AND request_token NOT GLOB '*[^a-z2-7]*'),
    owner_user_id          INTEGER REFERENCES users (id) ON DELETE RESTRICT,
    owner_group_id         INTEGER REFERENCES groups (id) ON DELETE RESTRICT,
    shared_by_user_id      INTEGER REFERENCES users (id) ON DELETE RESTRICT,
    created_by_user_id     INTEGER REFERENCES users (id) ON DELETE RESTRICT,
    e2e_rekey_suggested_at INTEGER,
    title                  TEXT NOT NULL CHECK (length(title) BETWEEN 1 AND 200),
    note                   TEXT NOT NULL DEFAULT '' CHECK (length(note) <= 2000),
    password_hash          TEXT CHECK (password_hash IS NULL
                                       OR (length(password_hash) <= 255 AND password_hash GLOB '$argon2id$*')),
    password_version       INTEGER NOT NULL DEFAULT 0 CHECK (password_version >= 0),
    server_encryption      INTEGER NOT NULL DEFAULT 0 CHECK (server_encryption IN (0, 1)),
    e2e                    INTEGER NOT NULL DEFAULT 0 CHECK (e2e IN (0, 1)),
    expires_at             INTEGER,
    max_files              INTEGER CHECK (max_files IS NULL OR max_files >= 1),
    max_file_bytes         INTEGER CHECK (max_file_bytes IS NULL OR max_file_bytes >= 1),
    row_version            INTEGER NOT NULL DEFAULT 1 CHECK (row_version >= 1),
    created_at             INTEGER NOT NULL,
    updated_at             INTEGER NOT NULL,
    deleted_at             INTEGER,
    deleted_by_user_id     INTEGER REFERENCES users (id) ON DELETE RESTRICT,
    CHECK (deleted_by_user_id IS NULL OR deleted_at IS NOT NULL),
    CHECK (owner_user_id IS NULL OR owner_group_id IS NULL),
    CHECK (shared_by_user_id IS NULL OR (owner_user_id IS NULL AND owner_group_id IS NULL))
);

CREATE INDEX idx_file_requests_owner_user ON file_requests (owner_user_id, created_at, id);
CREATE INDEX idx_file_requests_owner_group ON file_requests (owner_group_id, created_at, id);
CREATE INDEX idx_file_requests_created_by_user_id ON file_requests (created_by_user_id);
CREATE INDEX idx_file_requests_shared_by_user_id ON file_requests (shared_by_user_id);
CREATE INDEX idx_file_requests_deleted_by_user_id ON file_requests (deleted_by_user_id);
CREATE INDEX idx_file_requests_expires_at ON file_requests (expires_at) WHERE expires_at IS NOT NULL;
CREATE INDEX idx_file_requests_deleted_at ON file_requests (deleted_at) WHERE deleted_at IS NOT NULL;

CREATE TABLE file_request_members (
    file_request_id  INTEGER NOT NULL REFERENCES file_requests (id) ON DELETE CASCADE,
    user_id          INTEGER NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
    added_by_user_id INTEGER REFERENCES users (id) ON DELETE RESTRICT,
    added_at         INTEGER NOT NULL,
    PRIMARY KEY (file_request_id, user_id)
) WITHOUT ROWID;

CREATE INDEX idx_file_request_members_user_id ON file_request_members (user_id);
CREATE INDEX idx_file_request_members_added_by_user_id ON file_request_members (added_by_user_id);

CREATE TABLE file_request_member_groups (
    file_request_id  INTEGER NOT NULL REFERENCES file_requests (id) ON DELETE CASCADE,
    group_id         INTEGER NOT NULL REFERENCES groups (id) ON DELETE RESTRICT,
    added_by_user_id INTEGER REFERENCES users (id) ON DELETE RESTRICT,
    added_at         INTEGER NOT NULL,
    PRIMARY KEY (file_request_id, group_id)
) WITHOUT ROWID;

CREATE INDEX idx_file_request_member_groups_group_id ON file_request_member_groups (group_id);
CREATE INDEX idx_file_request_member_groups_added_by_user_id ON file_request_member_groups (added_by_user_id);

CREATE TABLE file_request_keys (
    id                 INTEGER PRIMARY KEY AUTOINCREMENT,
    file_request_id    INTEGER REFERENCES file_requests (id) ON DELETE CASCADE,
    public_key         BLOB NOT NULL CHECK (length(public_key) = 65),
    created_by_user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
    created_at         INTEGER NOT NULL,
    retired_at         INTEGER,
    CHECK (file_request_id IS NOT NULL OR retired_at IS NOT NULL)
);

CREATE INDEX idx_file_request_keys_file_request_id ON file_request_keys (file_request_id);
CREATE UNIQUE INDEX uq_file_request_keys_active ON file_request_keys (file_request_id) WHERE retired_at IS NULL;
CREATE INDEX idx_file_request_keys_created_by_user_id ON file_request_keys (created_by_user_id);

CREATE TABLE file_request_key_shares (
    id                  INTEGER PRIMARY KEY AUTOINCREMENT,
    file_request_key_id INTEGER NOT NULL REFERENCES file_request_keys (id) ON DELETE CASCADE,
    user_id             INTEGER REFERENCES users (id) ON DELETE RESTRICT,
    group_id            INTEGER REFERENCES groups (id) ON DELETE RESTRICT,
    group_key_id        INTEGER REFERENCES group_e2e_keys (id) ON DELETE RESTRICT,
    wrapped_by_user_id  INTEGER NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
    wrapped_private_key BLOB NOT NULL CHECK (length(wrapped_private_key) = 126),
    created_at          INTEGER NOT NULL,
    CHECK ((user_id IS NULL) <> (group_id IS NULL)),
    CHECK ((group_id IS NULL) = (group_key_id IS NULL))
);

CREATE UNIQUE INDEX uq_file_request_key_shares_user ON file_request_key_shares (file_request_key_id, user_id)
    WHERE user_id IS NOT NULL;
CREATE UNIQUE INDEX uq_file_request_key_shares_group ON file_request_key_shares (file_request_key_id, group_id)
    WHERE group_id IS NOT NULL;
CREATE INDEX idx_file_request_key_shares_key_id ON file_request_key_shares (file_request_key_id);
CREATE INDEX idx_file_request_key_shares_user_id ON file_request_key_shares (user_id);
CREATE INDEX idx_file_request_key_shares_group_id ON file_request_key_shares (group_id);
CREATE INDEX idx_file_request_key_shares_group_key_id ON file_request_key_shares (group_key_id);
CREATE INDEX idx_file_request_key_shares_wrapped_by_user_id ON file_request_key_shares (wrapped_by_user_id);

-- ---------------------------------------------------------------------------
-- Files
-- ---------------------------------------------------------------------------

-- A file is end-to-end encrypted when e2e_meta is not NULL. Its owner is the
-- user (owner_user_id), the group (owner_group_id), the shared area (both
-- NULL, sent files only) or the file request (file_request_id, received files).
CREATE TABLE files (
    id                  INTEGER PRIMARY KEY AUTOINCREMENT,
    share_token         TEXT UNIQUE
                        CHECK (share_token IS NULL
                               OR (length(share_token) = 26 AND share_token NOT GLOB '*[^a-z2-7]*')),
    hotlink_token       TEXT UNIQUE
                        CHECK (hotlink_token IS NULL
                               OR (length(hotlink_token) = 26 AND hotlink_token NOT GLOB '*[^a-z2-7]*')),
    owner_user_id       INTEGER REFERENCES users (id) ON DELETE RESTRICT,
    owner_group_id      INTEGER REFERENCES groups (id) ON DELETE RESTRICT,
    shared_by_user_id   INTEGER REFERENCES users (id) ON DELETE RESTRICT,
    received            INTEGER NOT NULL DEFAULT 0 CHECK (received IN (0, 1)),
    uploaded_by_user_id INTEGER REFERENCES users (id) ON DELETE RESTRICT,
    deleted_by_user_id  INTEGER REFERENCES users (id) ON DELETE RESTRICT,
    file_request_id     INTEGER REFERENCES file_requests (id) ON DELETE RESTRICT,
    blob_id             INTEGER NOT NULL REFERENCES blobs (id) ON DELETE RESTRICT,
    name                TEXT NOT NULL,
    name_fold           TEXT NOT NULL CHECK (length(name_fold) <= 2048),
    content_type        TEXT NOT NULL CHECK (length(content_type) BETWEEN 3 AND 255),
    type_category       TEXT NOT NULL
                        CHECK (type_category IN ('image', 'video', 'audio', 'document', 'archive', 'other')),
    size_bytes          INTEGER NOT NULL CHECK (size_bytes >= 0),
    password_hash       TEXT CHECK (password_hash IS NULL
                                    OR (length(password_hash) <= 255
                                        AND (password_hash GLOB '$argon2id$*'
                                             OR password_hash GLOB '$sh-legacy-sha1-scrypt$*'))),
    password_version    INTEGER NOT NULL DEFAULT 0 CHECK (password_version >= 0),
    expires_at          INTEGER,
    downloads_remaining INTEGER CHECK (downloads_remaining IS NULL OR downloads_remaining >= 0),
    download_count      INTEGER NOT NULL DEFAULT 0 CHECK (download_count >= 0),
    last_downloaded_at  INTEGER,
    e2e_user_key_id     INTEGER REFERENCES user_e2e_keys (id) ON DELETE RESTRICT,
    e2e_request_key_id  INTEGER REFERENCES file_request_keys (id) ON DELETE RESTRICT,
    e2e_group_key_id    INTEGER REFERENCES group_e2e_keys (id) ON DELETE RESTRICT,
    e2e_wrapped_key     BLOB,
    e2e_meta            BLOB,
    comment             TEXT NOT NULL DEFAULT '' CHECK (length(comment) <= 1000),
    e2e_comment         BLOB CHECK (e2e_comment IS NULL OR length(e2e_comment) = 4141),
    uploader_token_hash TEXT
                        CHECK (uploader_token_hash IS NULL
                               OR (length(uploader_token_hash) = 64
                                   AND uploader_token_hash NOT GLOB '*[^0-9a-f]*')),
    row_version         INTEGER NOT NULL DEFAULT 1 CHECK (row_version >= 1),
    created_at          INTEGER NOT NULL,
    updated_at          INTEGER NOT NULL,
    deleted_at          INTEGER,
    deleted_by_uploader INTEGER NOT NULL DEFAULT 0 CHECK (deleted_by_uploader IN (0, 1)),
    CHECK ((e2e_meta IS NULL AND length(CAST(name AS BLOB)) BETWEEN 1 AND 255)
           OR (e2e_meta IS NOT NULL AND name = '')),
    CHECK ((name = '') = (name_fold = '')),
    CHECK (owner_user_id IS NULL OR owner_group_id IS NULL),
    CHECK (deleted_by_uploader = 0
           OR (received = 1 AND deleted_at IS NOT NULL AND deleted_by_user_id IS NULL)),
    CHECK (file_request_id IS NULL
           OR (received = 1 AND owner_user_id IS NULL AND owner_group_id IS NULL)),
    CHECK (received = 0 OR file_request_id IS NOT NULL
           OR owner_user_id IS NOT NULL OR owner_group_id IS NOT NULL),
    CHECK (received = 0
           OR (share_token IS NULL AND hotlink_token IS NULL AND uploaded_by_user_id IS NULL
               AND shared_by_user_id IS NULL AND expires_at IS NULL
               AND downloads_remaining IS NULL AND password_hash IS NULL)),
    CHECK (received = 1 OR (file_request_id IS NULL AND share_token IS NOT NULL)),
    CHECK (shared_by_user_id IS NULL OR (owner_user_id IS NULL AND owner_group_id IS NULL)),
    CHECK (hotlink_token IS NULL OR (password_hash IS NULL AND e2e_meta IS NULL)),
    CHECK ((e2e_user_key_id IS NOT NULL) + (e2e_request_key_id IS NOT NULL)
           + (e2e_group_key_id IS NOT NULL) <= 1),
    CHECK ((e2e_wrapped_key IS NOT NULL)
           = (e2e_user_key_id IS NOT NULL OR e2e_request_key_id IS NOT NULL OR e2e_group_key_id IS NOT NULL)),
    CHECK (e2e_wrapped_key IS NULL
           OR (e2e_user_key_id IS NOT NULL AND length(e2e_wrapped_key) = 61)
           OR (e2e_user_key_id IS NULL AND length(e2e_wrapped_key) = 126)),
    CHECK (e2e_meta IS NOT NULL OR e2e_wrapped_key IS NULL),
    CHECK (e2e_request_key_id IS NULL OR received = 1),
    CHECK (e2e_group_key_id IS NULL OR file_request_id IS NULL),
    CHECK (downloads_remaining IS NULL OR downloads_remaining > 0 OR last_downloaded_at IS NOT NULL),
    CHECK ((received = 1 AND e2e_meta IS NULL) OR comment = ''),
    CHECK ((e2e_comment IS NOT NULL) = (received = 1 AND e2e_meta IS NOT NULL)),
    CHECK (uploader_token_hash IS NULL OR file_request_id IS NOT NULL)
);

CREATE INDEX idx_files_owner_user ON files (owner_user_id, created_at, id);
CREATE INDEX idx_files_owner_group ON files (owner_group_id, created_at, id);
CREATE INDEX idx_files_file_request ON files (file_request_id, created_at, id);
CREATE INDEX idx_files_uploader_token ON files (uploader_token_hash, created_at, id);
CREATE INDEX idx_files_uploaded_by_user_id ON files (uploaded_by_user_id);
CREATE INDEX idx_files_shared_by_user_id ON files (shared_by_user_id);
CREATE INDEX idx_files_deleted_by_user_id ON files (deleted_by_user_id);
CREATE INDEX idx_files_blob_id ON files (blob_id);
CREATE INDEX idx_files_e2e_user_key_id ON files (e2e_user_key_id);
CREATE INDEX idx_files_e2e_request_key_id ON files (e2e_request_key_id);
CREATE INDEX idx_files_e2e_group_key_id ON files (e2e_group_key_id);
CREATE INDEX idx_files_created ON files (created_at, id);
CREATE INDEX idx_files_expires ON files (expires_at, id);
CREATE INDEX idx_files_name ON files ((name = ''), name_fold, id);
CREATE INDEX idx_files_size ON files (size_bytes, id);
CREATE INDEX idx_files_download_count ON files (download_count, id);
CREATE INDEX idx_files_downloads_exhausted ON files (last_downloaded_at) WHERE downloads_remaining = 0;
CREATE INDEX idx_files_deleted_at ON files (deleted_at) WHERE deleted_at IS NOT NULL;
CREATE INDEX idx_files_received_created ON files (created_at) WHERE received = 1;

-- ---------------------------------------------------------------------------
-- Uploads
-- ---------------------------------------------------------------------------

-- A session is end-to-end encrypted when e2e_header is not NULL.
CREATE TABLE upload_sessions (
    id                    INTEGER PRIMARY KEY AUTOINCREMENT,
    public_id             TEXT NOT NULL UNIQUE
                          CHECK (length(public_id) = 26 AND public_id NOT GLOB '*[^a-z2-7]*'),
    write_token_hash      TEXT NOT NULL
                          CHECK (length(write_token_hash) = 64 AND write_token_hash NOT GLOB '*[^0-9a-f]*'),
    kind                  TEXT NOT NULL CHECK (kind IN ('user', 'request', 'replace')),
    user_id               INTEGER REFERENCES users (id) ON DELETE RESTRICT,
    owner_group_id        INTEGER REFERENCES groups (id) ON DELETE RESTRICT,
    api_key_id            INTEGER REFERENCES api_keys (id) ON DELETE SET NULL,
    file_request_id       INTEGER REFERENCES file_requests (id) ON DELETE RESTRICT,
    replace_file_id       INTEGER REFERENCES files (id) ON DELETE SET NULL,
    storage_backend_id    INTEGER NOT NULL REFERENCES storage_backends (id) ON DELETE RESTRICT,
    object_key            TEXT NOT NULL CHECK (length(object_key) = 32 AND object_key NOT GLOB '*[^0-9a-f]*'),
    s3_upload_id          TEXT CHECK (s3_upload_id IS NULL OR length(s3_upload_id) BETWEEN 1 AND 1024),
    name                  TEXT NOT NULL,
    declared_content_type TEXT NOT NULL CHECK (length(declared_content_type) BETWEEN 3 AND 255),
    detected_content_type TEXT CHECK (detected_content_type IS NULL
                                      OR length(detected_content_type) BETWEEN 3 AND 255),
    declared_size         INTEGER NOT NULL CHECK (declared_size >= 0),
    chunk_bytes           INTEGER NOT NULL CHECK (chunk_bytes >= 1),
    chunk_count           INTEGER NOT NULL CHECK (chunk_count >= 1),
    server_header         BLOB,
    kek_id                INTEGER,
    wrapped_dek           BLOB,
    e2e_header            BLOB,
    e2e_user_key_id       INTEGER REFERENCES user_e2e_keys (id) ON DELETE RESTRICT,
    e2e_request_key_id    INTEGER REFERENCES file_request_keys (id) ON DELETE RESTRICT,
    e2e_group_key_id      INTEGER REFERENCES group_e2e_keys (id) ON DELETE RESTRICT,
    e2e_wrapped_key       BLOB,
    e2e_meta              BLOB,
    comment               TEXT NOT NULL DEFAULT '' CHECK (length(comment) <= 1000),
    e2e_comment           BLOB CHECK (e2e_comment IS NULL OR length(e2e_comment) = 4141),
    uploader_token_hash   TEXT
                          CHECK (uploader_token_hash IS NULL
                                 OR (length(uploader_token_hash) = 64
                                     AND uploader_token_hash NOT GLOB '*[^0-9a-f]*')),
    as_shared             INTEGER NOT NULL DEFAULT 0 CHECK (as_shared IN (0, 1)),
    file_expires_at       INTEGER,
    file_expires_in       INTEGER CHECK (file_expires_in IS NULL OR file_expires_in >= 60),
    file_downloads        INTEGER CHECK (file_downloads IS NULL OR file_downloads >= 1),
    file_password_hash    TEXT CHECK (file_password_hash IS NULL
                                      OR (length(file_password_hash) <= 255
                                          AND file_password_hash GLOB '$argon2id$*')),
    uploader_ip           TEXT CHECK (uploader_ip IS NULL OR length(uploader_ip) <= 45),
    status                TEXT NOT NULL
                          CHECK (status IN ('open', 'completing', 'completed', 'aborted', 'expired', 'failed')),
    error_code            TEXT CHECK (error_code IS NULL OR length(error_code) BETWEEN 1 AND 64),
    result_file_id        INTEGER REFERENCES files (id) ON DELETE SET NULL,
    created_at            INTEGER NOT NULL,
    last_activity_at      INTEGER NOT NULL,
    expires_at            INTEGER NOT NULL,
    finished_at           INTEGER,
    CHECK ((e2e_meta IS NULL AND length(CAST(name AS BLOB)) BETWEEN 1 AND 255)
           OR (e2e_meta IS NOT NULL AND name = '')),
    CHECK (kind <> 'request'
           OR (file_request_id IS NOT NULL AND user_id IS NULL AND file_expires_at IS NULL
               AND file_expires_in IS NULL AND file_downloads IS NULL AND file_password_hash IS NULL
               AND as_shared = 0)),
    CHECK (kind = 'request'
           OR (file_request_id IS NULL
               AND (user_id IS NOT NULL
                    OR (api_key_id IS NULL
                        AND (as_shared = 1 OR owner_group_id IS NOT NULL OR kind = 'replace'))))),
    CHECK (kind = 'request' OR (comment = '' AND e2e_comment IS NULL)),
    CHECK (kind <> 'request' OR (e2e_comment IS NOT NULL) = (e2e_request_key_id IS NOT NULL)),
    CHECK (e2e_request_key_id IS NULL OR comment = ''),
    CHECK ((uploader_token_hash IS NOT NULL) = (kind = 'request')),
    CHECK (kind = 'user' OR owner_group_id IS NULL),
    CHECK (NOT (as_shared = 1 AND owner_group_id IS NOT NULL)),
    CHECK (file_expires_at IS NULL OR file_expires_in IS NULL),
    CHECK ((server_header IS NULL) = (kek_id IS NULL) AND (kek_id IS NULL) = (wrapped_dek IS NULL)),
    CHECK ((e2e_user_key_id IS NOT NULL) + (e2e_request_key_id IS NOT NULL)
           + (e2e_group_key_id IS NOT NULL) <= 1),
    CHECK ((e2e_wrapped_key IS NOT NULL)
           = (e2e_user_key_id IS NOT NULL OR e2e_request_key_id IS NOT NULL OR e2e_group_key_id IS NOT NULL)),
    CHECK (e2e_wrapped_key IS NULL
           OR (e2e_user_key_id IS NOT NULL AND length(e2e_wrapped_key) = 61)
           OR (e2e_user_key_id IS NULL AND length(e2e_wrapped_key) = 126)),
    CHECK (e2e_request_key_id IS NULL OR kind = 'request'),
    CHECK (e2e_group_key_id IS NULL
           OR (kind = 'user' AND owner_group_id IS NOT NULL) OR kind = 'replace'),
    CHECK ((e2e_header IS NOT NULL AND e2e_meta IS NOT NULL)
           OR (e2e_header IS NULL AND e2e_meta IS NULL AND e2e_wrapped_key IS NULL)),
    CHECK ((status = 'failed' AND error_code IS NOT NULL)
           OR status = 'aborted'
           OR (status NOT IN ('failed', 'aborted') AND error_code IS NULL)),
    CHECK ((finished_at IS NOT NULL) = (status IN ('completed', 'aborted', 'expired', 'failed')))
);

CREATE INDEX idx_upload_sessions_user_id ON upload_sessions (user_id);
CREATE INDEX idx_upload_sessions_owner_group_id ON upload_sessions (owner_group_id);
CREATE INDEX idx_upload_sessions_api_key_id ON upload_sessions (api_key_id);
CREATE INDEX idx_upload_sessions_file_request_id ON upload_sessions (file_request_id);
CREATE INDEX idx_upload_sessions_replace_file_id ON upload_sessions (replace_file_id);
CREATE INDEX idx_upload_sessions_storage_backend_id ON upload_sessions (storage_backend_id);
CREATE INDEX idx_upload_sessions_e2e_user_key_id ON upload_sessions (e2e_user_key_id);
CREATE INDEX idx_upload_sessions_e2e_request_key_id ON upload_sessions (e2e_request_key_id);
CREATE INDEX idx_upload_sessions_e2e_group_key_id ON upload_sessions (e2e_group_key_id);
CREATE INDEX idx_upload_sessions_result_file_id ON upload_sessions (result_file_id);
CREATE INDEX idx_upload_sessions_open_expires ON upload_sessions (expires_at) WHERE status = 'open';
CREATE INDEX idx_upload_sessions_completing ON upload_sessions (last_activity_at) WHERE status = 'completing';
CREATE INDEX idx_upload_sessions_finished_at ON upload_sessions (finished_at) WHERE finished_at IS NOT NULL;

CREATE TABLE upload_chunks (
    upload_session_id INTEGER NOT NULL REFERENCES upload_sessions (id) ON DELETE CASCADE,
    chunk_index       INTEGER NOT NULL CHECK (chunk_index >= 0),
    received_size     INTEGER NOT NULL CHECK (received_size >= 0),
    received_sha256   TEXT NOT NULL CHECK (length(received_sha256) = 64 AND received_sha256 NOT GLOB '*[^0-9a-f]*'),
    stored_sha256     TEXT NOT NULL CHECK (length(stored_sha256) = 64 AND stored_sha256 NOT GLOB '*[^0-9a-f]*'),
    etag              TEXT CHECK (etag IS NULL OR length(etag) <= 256),
    received_at       INTEGER NOT NULL,
    PRIMARY KEY (upload_session_id, chunk_index)
) WITHOUT ROWID;

-- ---------------------------------------------------------------------------
-- Imported links, saved filters, logs and statistics
-- ---------------------------------------------------------------------------

CREATE TABLE legacy_links (
    kind        TEXT NOT NULL CHECK (kind IN ('download', 'hotlink')),
    legacy_id   TEXT NOT NULL
                CHECK (length(legacy_id) BETWEEN 1 AND 128
                       AND length(CAST(legacy_id AS BLOB)) = length(legacy_id)
                       AND legacy_id NOT GLOB '*[^A-Za-z0-9._~-]*'
                       AND legacy_id NOT IN ('.', '..')),
    file_id     INTEGER REFERENCES files (id) ON DELETE SET NULL,
    imported_at INTEGER NOT NULL,
    PRIMARY KEY (kind, legacy_id)
) WITHOUT ROWID;

CREATE INDEX idx_legacy_links_file_id ON legacy_links (file_id);

CREATE TABLE saved_filters (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id       INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name          TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    query         TEXT NOT NULL CHECK (length(query) <= 4096 AND query NOT GLOB '*[^ -~]*'),
    vocab_version INTEGER NOT NULL DEFAULT 1 CHECK (vocab_version >= 1),
    row_version   INTEGER NOT NULL DEFAULT 1 CHECK (row_version >= 1),
    created_at    INTEGER NOT NULL,
    updated_at    INTEGER NOT NULL,
    UNIQUE (user_id, name)
);

-- Log and statistics tables have no foreign keys: their rows outlive the rows
-- they mention.
CREATE TABLE audit_logs (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    occurred_at    INTEGER NOT NULL,
    actor_type     TEXT NOT NULL CHECK (actor_type IN ('user', 'api_key', 'cli_local', 'system', 'anonymous')),
    actor_user_id  INTEGER,
    actor_name     TEXT CHECK (actor_name IS NULL OR length(actor_name) BETWEEN 3 AND 254),
    api_key_id     INTEGER,
    api_key_prefix TEXT CHECK (api_key_prefix IS NULL
                               OR (length(api_key_prefix) = 12 AND api_key_prefix GLOB 'shk_*')),
    action         TEXT NOT NULL CHECK (length(action) BETWEEN 1 AND 64 AND action NOT GLOB '*[^a-z0-9_.]*'),
    target_type    TEXT CHECK (target_type IS NULL
                               OR target_type IN ('file', 'file_request', 'user', 'group', 'api_key', 'session',
                                                  'settings', 'system', 'log', 'storage_backend', 'blob')),
    target_id      INTEGER,
    result         TEXT NOT NULL CHECK (result IN ('success', 'failure')),
    ip             TEXT CHECK (ip IS NULL OR length(ip) <= 45),
    user_agent     TEXT CHECK (user_agent IS NULL OR length(user_agent) <= 256),
    details        TEXT NOT NULL DEFAULT '{}' CHECK (length(CAST(details AS BLOB)) <= 8192),
    CHECK (user_agent IS NULL OR ip IS NOT NULL),
    CHECK ((api_key_id IS NULL) = (api_key_prefix IS NULL)),
    CHECK ((actor_user_id IS NULL) = (actor_name IS NULL)),
    CHECK (actor_type <> 'anonymous' OR (actor_user_id IS NULL AND api_key_id IS NULL)),
    CHECK (target_id IS NULL OR target_type IS NOT NULL)
);

CREATE INDEX idx_audit_logs_occurred_at ON audit_logs (occurred_at);
CREATE INDEX idx_audit_logs_actor ON audit_logs (actor_user_id, occurred_at) WHERE actor_user_id IS NOT NULL;
CREATE INDEX idx_audit_logs_target ON audit_logs (target_type, target_id, occurred_at) WHERE target_type IS NOT NULL;
CREATE INDEX idx_audit_logs_ip ON audit_logs (ip) WHERE ip IS NOT NULL;
CREATE INDEX idx_audit_logs_ip_occurred_at ON audit_logs (occurred_at) WHERE ip IS NOT NULL;

CREATE TABLE access_logs (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    occurred_at     INTEGER NOT NULL,
    event           TEXT NOT NULL CHECK (length(event) BETWEEN 1 AND 64 AND event NOT GLOB '*[^a-z0-9_.]*'),
    file_id         INTEGER,
    file_request_id INTEGER,
    file_name       TEXT CHECK (file_name IS NULL OR length(CAST(file_name AS BLOB)) <= 255),
    request_title   TEXT CHECK (request_title IS NULL OR length(request_title) <= 200),
    ip              TEXT CHECK (ip IS NULL OR length(ip) <= 45),
    user_agent      TEXT CHECK (user_agent IS NULL OR length(user_agent) <= 256),
    CHECK (user_agent IS NULL OR ip IS NOT NULL)
);

CREATE INDEX idx_access_logs_occurred_at ON access_logs (occurred_at);
CREATE INDEX idx_access_logs_file ON access_logs (file_id, occurred_at) WHERE file_id IS NOT NULL;
CREATE INDEX idx_access_logs_file_request ON access_logs (file_request_id, occurred_at)
    WHERE file_request_id IS NOT NULL;
CREATE INDEX idx_access_logs_ip ON access_logs (ip) WHERE ip IS NOT NULL;
CREATE INDEX idx_access_logs_ip_occurred_at ON access_logs (occurred_at) WHERE ip IS NOT NULL;

CREATE TABLE usage_stats (
    bucket_start    INTEGER PRIMARY KEY CHECK (bucket_start >= 0 AND bucket_start % 900 = 0),
    downloads       INTEGER NOT NULL DEFAULT 0 CHECK (downloads >= 0),
    bytes_sent      INTEGER NOT NULL DEFAULT 0 CHECK (bytes_sent >= 0),
    uploads         INTEGER NOT NULL DEFAULT 0 CHECK (uploads >= 0),
    bytes_received  INTEGER NOT NULL DEFAULT 0 CHECK (bytes_received >= 0),
    request_uploads INTEGER NOT NULL DEFAULT 0 CHECK (request_uploads >= 0)
);

-- ---------------------------------------------------------------------------
-- Triggers: settings and state
-- ---------------------------------------------------------------------------

-- +goose StatementBegin
CREATE TRIGGER trg_system_state_no_delete
BEFORE DELETE ON system_state
BEGIN
    SELECT RAISE(ABORT, 'system_state_undeletable');
END;
-- +goose StatementEnd

-- ---------------------------------------------------------------------------
-- Triggers: users
-- ---------------------------------------------------------------------------

-- +goose StatementBegin
CREATE TRIGGER trg_users_no_delete
BEFORE DELETE ON users
BEGIN
    SELECT RAISE(ABORT, 'user_undeletable');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_users_keep_last_admin
BEFORE UPDATE OF role, deleted_at ON users
WHEN OLD.role = 'admin' AND OLD.deleted_at IS NULL
     AND (NEW.role IS NOT 'admin' OR NEW.deleted_at IS NOT NULL)
     AND NOT EXISTS (SELECT 1 FROM users
                     WHERE role = 'admin' AND deleted_at IS NULL AND id <> OLD.id)
BEGIN
    SELECT RAISE(ABORT, 'last_active_admin');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_users_deletion_final
BEFORE UPDATE OF deleted_at ON users
WHEN OLD.deleted_at IS NOT NULL AND NEW.deleted_at IS NOT OLD.deleted_at
BEGIN
    SELECT RAISE(ABORT, 'user_deletion_final');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_users_anonymization_final
BEFORE UPDATE OF anonymized_at ON users
WHEN OLD.anonymized_at IS NOT NULL AND NEW.anonymized_at IS NOT OLD.anonymized_at
BEGIN
    SELECT RAISE(ABORT, 'user_anonymization_final');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_users_soft_delete
AFTER UPDATE OF deleted_at ON users
WHEN OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL
BEGIN
    DELETE FROM sessions WHERE user_id = NEW.id;
    UPDATE api_keys
       SET revoked_at = NEW.deleted_at, key_enc = NULL, row_version = row_version + 1
     WHERE user_id = NEW.id AND revoked_at IS NULL;
    DELETE FROM file_request_members WHERE user_id = NEW.id;
    DELETE FROM file_request_key_shares WHERE user_id = NEW.id;
    DELETE FROM group_members WHERE user_id = NEW.id;
    DELETE FROM password_reset_tokens WHERE user_id = NEW.id;
    DELETE FROM email_change_requests WHERE user_id = NEW.id;
END;
-- +goose StatementEnd

-- ---------------------------------------------------------------------------
-- Triggers: permissions (a manage permission always comes with its view
-- permission; the rows are never updated)
-- ---------------------------------------------------------------------------

-- +goose StatementBegin
CREATE TRIGGER trg_user_permissions_add_view
AFTER INSERT ON user_permissions
WHEN NEW.permission GLOB '*.manage'
BEGIN
    INSERT INTO user_permissions (user_id, permission, granted_at)
    SELECT NEW.user_id, substr(NEW.permission, 1, length(NEW.permission) - 7) || '.view', NEW.granted_at
    WHERE NOT EXISTS (SELECT 1 FROM user_permissions
                      WHERE user_id = NEW.user_id
                        AND permission = substr(NEW.permission, 1, length(NEW.permission) - 7) || '.view');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_user_permissions_keep_view
BEFORE DELETE ON user_permissions
WHEN OLD.permission GLOB '*.view'
     AND EXISTS (SELECT 1 FROM user_permissions
                 WHERE user_id = OLD.user_id
                   AND permission = substr(OLD.permission, 1, length(OLD.permission) - 5) || '.manage')
BEGIN
    SELECT RAISE(ABORT, 'view_required_by_manage');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_user_permissions_no_update
BEFORE UPDATE OF user_id, permission ON user_permissions
BEGIN
    SELECT RAISE(ABORT, 'row_key_immutable');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_group_permissions_group_deleted
BEFORE INSERT ON group_permissions
WHEN (SELECT deleted_at FROM groups WHERE id = NEW.group_id) IS NOT NULL
BEGIN
    SELECT RAISE(ABORT, 'group_deleted');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_group_permissions_add_view
AFTER INSERT ON group_permissions
WHEN NEW.permission GLOB '*.manage'
BEGIN
    INSERT INTO group_permissions (group_id, permission, granted_at)
    SELECT NEW.group_id, substr(NEW.permission, 1, length(NEW.permission) - 7) || '.view', NEW.granted_at
    WHERE NOT EXISTS (SELECT 1 FROM group_permissions
                      WHERE group_id = NEW.group_id
                        AND permission = substr(NEW.permission, 1, length(NEW.permission) - 7) || '.view');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_group_permissions_keep_view
BEFORE DELETE ON group_permissions
WHEN OLD.permission GLOB '*.view'
     AND EXISTS (SELECT 1 FROM group_permissions
                 WHERE group_id = OLD.group_id
                   AND permission = substr(OLD.permission, 1, length(OLD.permission) - 5) || '.manage')
BEGIN
    SELECT RAISE(ABORT, 'view_required_by_manage');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_group_permissions_no_update
BEFORE UPDATE OF group_id, permission ON group_permissions
BEGIN
    SELECT RAISE(ABORT, 'row_key_immutable');
END;
-- +goose StatementEnd

-- ---------------------------------------------------------------------------
-- Triggers: groups and group members
-- ---------------------------------------------------------------------------

-- +goose StatementBegin
CREATE TRIGGER trg_groups_no_delete
BEFORE DELETE ON groups
BEGIN
    SELECT RAISE(ABORT, 'group_undeletable');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_groups_deletion_final
BEFORE UPDATE OF deleted_at ON groups
WHEN OLD.deleted_at IS NOT NULL AND NEW.deleted_at IS NOT OLD.deleted_at
BEGIN
    SELECT RAISE(ABORT, 'group_deletion_final');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_groups_delete_in_use
BEFORE UPDATE OF deleted_at ON groups
WHEN OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL
     AND (EXISTS (SELECT 1 FROM files WHERE owner_group_id = NEW.id AND deleted_at IS NULL)
          OR EXISTS (SELECT 1 FROM file_requests WHERE owner_group_id = NEW.id AND deleted_at IS NULL)
          OR EXISTS (SELECT 1 FROM upload_sessions
                     WHERE owner_group_id = NEW.id AND status IN ('open', 'completing')))
BEGIN
    SELECT RAISE(ABORT, 'group_in_use');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_groups_soft_delete
AFTER UPDATE OF deleted_at ON groups
WHEN OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL
BEGIN
    DELETE FROM group_members WHERE group_id = NEW.id;
    DELETE FROM group_permissions WHERE group_id = NEW.id AND permission GLOB '*.manage';
    DELETE FROM group_permissions WHERE group_id = NEW.id;
    DELETE FROM file_request_member_groups WHERE group_id = NEW.id;
    DELETE FROM file_request_key_shares WHERE group_id = NEW.id;
    UPDATE group_e2e_keys SET retired_at = NEW.deleted_at WHERE group_id = NEW.id AND retired_at IS NULL;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_group_members_check_insert
BEFORE INSERT ON group_members
BEGIN
    SELECT RAISE(ABORT, 'group_deleted')
    WHERE (SELECT deleted_at FROM groups WHERE id = NEW.group_id) IS NOT NULL;
    SELECT RAISE(ABORT, 'user_deleted')
    WHERE (SELECT deleted_at FROM users WHERE id = NEW.user_id) IS NOT NULL;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_group_members_drop_key_shares
AFTER DELETE ON group_members
BEGIN
    DELETE FROM group_e2e_key_shares
     WHERE user_id = OLD.user_id
       AND group_e2e_key_id IN (SELECT id FROM group_e2e_keys WHERE group_id = OLD.group_id);
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_group_members_no_update
BEFORE UPDATE OF group_id, user_id ON group_members
BEGIN
    SELECT RAISE(ABORT, 'row_key_immutable');
END;
-- +goose StatementEnd

-- ---------------------------------------------------------------------------
-- Triggers: group keys
-- ---------------------------------------------------------------------------

-- +goose StatementBegin
CREATE TRIGGER trg_group_e2e_keys_check_insert
BEFORE INSERT ON group_e2e_keys
BEGIN
    SELECT RAISE(ABORT, 'group_deleted')
    WHERE (SELECT deleted_at FROM groups WHERE id = NEW.group_id) IS NOT NULL;
    SELECT RAISE(ABORT, 'group_key_mismatch')
    WHERE NEW.prev_key_id IS NOT NULL
      AND (SELECT group_id FROM group_e2e_keys WHERE id = NEW.prev_key_id) IS NOT NEW.group_id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_group_e2e_keys_no_update
BEFORE UPDATE OF group_id, prev_key_id ON group_e2e_keys
BEGIN
    SELECT RAISE(ABORT, 'row_key_immutable');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_group_e2e_key_shares_check_insert
BEFORE INSERT ON group_e2e_key_shares
BEGIN
    SELECT RAISE(ABORT, 'group_key_retired')
    WHERE (SELECT retired_at FROM group_e2e_keys WHERE id = NEW.group_e2e_key_id) IS NOT NULL;
    SELECT RAISE(ABORT, 'not_group_member')
    WHERE NOT EXISTS (SELECT 1
                        FROM group_e2e_keys AS k
                        JOIN group_members AS m ON m.group_id = k.group_id
                       WHERE k.id = NEW.group_e2e_key_id AND m.user_id = NEW.user_id);
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_group_e2e_key_shares_no_update
BEFORE UPDATE OF group_e2e_key_id, user_id ON group_e2e_key_shares
BEGIN
    SELECT RAISE(ABORT, 'row_key_immutable');
END;
-- +goose StatementEnd

-- ---------------------------------------------------------------------------
-- Triggers: storage
-- ---------------------------------------------------------------------------

-- +goose StatementBegin
CREATE TRIGGER trg_storage_backends_immutable
BEFORE UPDATE OF kind, name, location ON storage_backends
WHEN NEW.kind IS NOT OLD.kind OR NEW.name IS NOT OLD.name OR NEW.location IS NOT OLD.location
BEGIN
    SELECT RAISE(ABORT, 'storage_backend_immutable');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_storage_backends_keep_in_use
BEFORE DELETE ON storage_backends
WHEN OLD.kind = 'local' OR OLD.is_upload_target = 1
BEGIN
    SELECT RAISE(ABORT, 'storage_backend_undeletable');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_blobs_keep_referenced
BEFORE DELETE ON blobs
WHEN OLD.ref_count >= 1
BEGIN
    SELECT RAISE(ABORT, 'blob_referenced');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_blobs_queue_deleted
AFTER DELETE ON blobs
BEGIN
    INSERT INTO storage_garbage (storage_backend_id, object_key, reason, enqueued_at, not_before)
    SELECT OLD.storage_backend_id, OLD.object_key, 'unreferenced',
           CAST(strftime('%s', 'now') AS INTEGER), CAST(strftime('%s', 'now') AS INTEGER)
    WHERE NOT EXISTS (SELECT 1 FROM storage_garbage
                      WHERE storage_backend_id = OLD.storage_backend_id AND object_key = OLD.object_key);
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_blobs_queue_rewritten
AFTER UPDATE OF storage_backend_id, object_key ON blobs
WHEN NEW.storage_backend_id IS NOT OLD.storage_backend_id OR NEW.object_key IS NOT OLD.object_key
BEGIN
    INSERT INTO storage_garbage (storage_backend_id, object_key, reason, enqueued_at, not_before)
    SELECT OLD.storage_backend_id, OLD.object_key, 'rewritten',
           CAST(strftime('%s', 'now') AS INTEGER), CAST(strftime('%s', 'now') AS INTEGER) + 21600
    WHERE NOT EXISTS (SELECT 1 FROM storage_garbage
                      WHERE storage_backend_id = OLD.storage_backend_id AND object_key = OLD.object_key);
END;
-- +goose StatementEnd

-- An S3 multipart upload of a session that ends without a file is queued
-- to be aborted (and its key deleted), in the transaction that ends it.
-- +goose StatementBegin
CREATE TRIGGER trg_upload_sessions_queue_multipart
AFTER UPDATE OF status ON upload_sessions
WHEN NEW.s3_upload_id IS NOT NULL AND NEW.status IN ('aborted', 'expired', 'failed')
     AND OLD.status IN ('open', 'completing')
BEGIN
    INSERT INTO storage_garbage (storage_backend_id, object_key, reason, s3_upload_id, enqueued_at, not_before)
    SELECT NEW.storage_backend_id, NEW.object_key, 'incomplete_upload', NEW.s3_upload_id,
           CAST(strftime('%s', 'now') AS INTEGER), CAST(strftime('%s', 'now') AS INTEGER)
    WHERE NOT EXISTS (SELECT 1 FROM storage_garbage
                      WHERE storage_backend_id = NEW.storage_backend_id AND object_key = NEW.object_key);
END;
-- +goose StatementEnd

-- ---------------------------------------------------------------------------
-- Triggers: file requests
-- ---------------------------------------------------------------------------

-- +goose StatementBegin
CREATE TRIGGER trg_file_requests_group_deleted_insert
BEFORE INSERT ON file_requests
WHEN NEW.deleted_at IS NULL AND NEW.owner_group_id IS NOT NULL
     AND (SELECT deleted_at FROM groups WHERE id = NEW.owner_group_id) IS NOT NULL
BEGIN
    SELECT RAISE(ABORT, 'group_deleted');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_file_requests_group_deleted_update
BEFORE UPDATE OF owner_group_id, deleted_at ON file_requests
WHEN NEW.deleted_at IS NULL AND NEW.owner_group_id IS NOT NULL
     AND (SELECT deleted_at FROM groups WHERE id = NEW.owner_group_id) IS NOT NULL
BEGIN
    SELECT RAISE(ABORT, 'group_deleted');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_file_requests_owner_group_not_member
BEFORE UPDATE OF owner_group_id ON file_requests
WHEN NEW.owner_group_id IS NOT NULL
     AND EXISTS (SELECT 1 FROM file_request_member_groups
                 WHERE file_request_id = NEW.id AND group_id = NEW.owner_group_id)
BEGIN
    SELECT RAISE(ABORT, 'owner_cannot_be_member');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_file_requests_owner_user_not_member
BEFORE UPDATE OF owner_user_id ON file_requests
WHEN NEW.owner_user_id IS NOT NULL
     AND EXISTS (SELECT 1 FROM file_request_members
                 WHERE file_request_id = NEW.id AND user_id = NEW.owner_user_id)
BEGIN
    SELECT RAISE(ABORT, 'owner_cannot_be_member');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_file_request_members_check_insert
BEFORE INSERT ON file_request_members
BEGIN
    SELECT RAISE(ABORT, 'owner_cannot_be_member')
    WHERE (SELECT owner_user_id FROM file_requests WHERE id = NEW.file_request_id) = NEW.user_id;
    SELECT RAISE(ABORT, 'user_deleted')
    WHERE (SELECT deleted_at FROM users WHERE id = NEW.user_id) IS NOT NULL;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_file_request_members_no_update
BEFORE UPDATE OF file_request_id, user_id ON file_request_members
BEGIN
    SELECT RAISE(ABORT, 'row_key_immutable');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_file_request_member_groups_check_insert
BEFORE INSERT ON file_request_member_groups
BEGIN
    SELECT RAISE(ABORT, 'group_deleted')
    WHERE (SELECT deleted_at FROM groups WHERE id = NEW.group_id) IS NOT NULL;
    SELECT RAISE(ABORT, 'owner_cannot_be_member')
    WHERE (SELECT owner_group_id FROM file_requests WHERE id = NEW.file_request_id) = NEW.group_id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_file_request_member_groups_no_update
BEFORE UPDATE OF file_request_id, group_id ON file_request_member_groups
BEGIN
    SELECT RAISE(ABORT, 'row_key_immutable');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_file_request_key_shares_check_insert
BEFORE INSERT ON file_request_key_shares
BEGIN
    SELECT RAISE(ABORT, 'group_deleted')
    WHERE NEW.group_id IS NOT NULL
      AND (SELECT deleted_at FROM groups WHERE id = NEW.group_id) IS NOT NULL;
    SELECT RAISE(ABORT, 'group_key_mismatch')
    WHERE NEW.group_id IS NOT NULL
      AND (SELECT group_id FROM group_e2e_keys WHERE id = NEW.group_key_id) IS NOT NEW.group_id;
    SELECT RAISE(ABORT, 'user_deleted')
    WHERE NEW.user_id IS NOT NULL
      AND (SELECT deleted_at FROM users WHERE id = NEW.user_id) IS NOT NULL;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_file_request_key_shares_no_update
BEFORE UPDATE OF file_request_key_id, user_id, group_id, group_key_id ON file_request_key_shares
BEGIN
    SELECT RAISE(ABORT, 'row_key_immutable');
END;
-- +goose StatementEnd

-- ---------------------------------------------------------------------------
-- Triggers: files and uploads
-- ---------------------------------------------------------------------------

-- +goose StatementBegin
CREATE TRIGGER trg_files_size_insert
BEFORE INSERT ON files
WHEN NEW.size_bytes IS NOT (SELECT content_size FROM blobs WHERE id = NEW.blob_id)
BEGIN
    SELECT RAISE(ABORT, 'size_mismatch');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_files_size_update
BEFORE UPDATE OF size_bytes, blob_id ON files
WHEN NEW.size_bytes IS NOT (SELECT content_size FROM blobs WHERE id = NEW.blob_id)
BEGIN
    SELECT RAISE(ABORT, 'size_mismatch');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_files_group_deleted_insert
BEFORE INSERT ON files
WHEN NEW.deleted_at IS NULL AND NEW.owner_group_id IS NOT NULL
     AND (SELECT deleted_at FROM groups WHERE id = NEW.owner_group_id) IS NOT NULL
BEGIN
    SELECT RAISE(ABORT, 'group_deleted');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_files_group_deleted_update
BEFORE UPDATE OF owner_group_id, deleted_at ON files
WHEN NEW.deleted_at IS NULL AND NEW.owner_group_id IS NOT NULL
     AND (SELECT deleted_at FROM groups WHERE id = NEW.owner_group_id) IS NOT NULL
BEGIN
    SELECT RAISE(ABORT, 'group_deleted');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_files_blob_ref_insert
AFTER INSERT ON files
BEGIN
    UPDATE blobs SET ref_count = ref_count + 1 WHERE id = NEW.blob_id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_files_blob_ref_delete
AFTER DELETE ON files
BEGIN
    UPDATE blobs SET ref_count = ref_count - 1 WHERE id = OLD.blob_id;
    DELETE FROM blobs WHERE id = OLD.blob_id AND ref_count = 0;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_files_blob_ref_update
AFTER UPDATE OF blob_id ON files
WHEN NEW.blob_id IS NOT OLD.blob_id
BEGIN
    UPDATE blobs SET ref_count = ref_count + 1 WHERE id = NEW.blob_id;
    UPDATE blobs SET ref_count = ref_count - 1 WHERE id = OLD.blob_id;
    DELETE FROM blobs WHERE id = OLD.blob_id AND ref_count = 0;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_upload_sessions_group_deleted
BEFORE INSERT ON upload_sessions
WHEN NEW.owner_group_id IS NOT NULL
     AND (SELECT deleted_at FROM groups WHERE id = NEW.owner_group_id) IS NOT NULL
BEGIN
    SELECT RAISE(ABORT, 'group_deleted');
END;
-- +goose StatementEnd

-- +goose Down
DROP TABLE usage_stats;
DROP TABLE access_logs;
DROP TABLE audit_logs;
DROP TABLE saved_filters;
DROP TABLE legacy_links;
DROP TABLE upload_chunks;
DROP TABLE upload_sessions;
DROP TABLE files;
DROP TABLE file_request_key_shares;
DROP TABLE file_request_keys;
DROP TABLE file_request_member_groups;
DROP TABLE file_request_members;
DROP TABLE file_requests;
DROP TABLE group_e2e_key_shares;
DROP TABLE group_e2e_keys;
DROP TABLE user_e2e_keys;
DROP TABLE storage_garbage;
DROP TABLE blobs;
DROP TABLE storage_backends;
DROP TABLE api_key_scopes;
DROP TABLE api_keys;
DROP TABLE email_change_requests;
DROP TABLE password_reset_tokens;
DROP TABLE sessions;
DROP TABLE user_totp_recovery_codes;
DROP TABLE site_logo;
DROP TABLE group_permissions;
DROP TABLE group_members;
DROP TABLE groups;
DROP TABLE user_permissions;
DROP TABLE users;
DROP TABLE system_state;
DROP TABLE settings;
