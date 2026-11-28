DROP TABLE IF EXISTS message_attachments;

ALTER TABLE messages DROP CONSTRAINT IF EXISTS messages_content_check;
ALTER TABLE messages ADD CONSTRAINT messages_content_check CHECK (
    deleted_at IS NOT NULL
    OR content_enc IS NOT NULL
    OR kind = 'system'
);

ALTER TABLE messages DROP COLUMN IF EXISTS has_attachments;
