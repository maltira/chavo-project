CREATE TABLE admin_storage_cleanup_jobs (
    object_key TEXT PRIMARY KEY,
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX idx_admin_storage_cleanup_due
    ON admin_storage_cleanup_jobs (next_attempt_at, object_key);

CREATE INDEX idx_message_attachments_object_key ON message_attachments (object_key);
CREATE INDEX idx_message_attachments_thumb_key ON message_attachments (thumb_key) WHERE thumb_key IS NOT NULL;
