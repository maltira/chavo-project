CREATE TABLE admin_avatar_cleanup_jobs (
    object_key TEXT PRIMARY KEY,
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX idx_admin_avatar_cleanup_due
    ON admin_avatar_cleanup_jobs (next_attempt_at, object_key);
