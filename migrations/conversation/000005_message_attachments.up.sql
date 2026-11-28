-- Вложения к сообщениям (фото, альбомы, файлы; поля duration_ms и waveform заложены для голосовых/кружков).
ALTER TABLE messages ADD COLUMN has_attachments BOOLEAN NOT NULL DEFAULT FALSE;

ALTER TABLE messages DROP CONSTRAINT messages_content_check;
ALTER TABLE messages ADD CONSTRAINT messages_content_check CHECK (
    deleted_at IS NOT NULL
    OR content_enc IS NOT NULL
    OR has_attachments
    OR kind = 'system'
);

CREATE TABLE message_attachments (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    message_id UUID REFERENCES messages (id) ON DELETE CASCADE,
    conversation_id UUID REFERENCES conversations (id) ON DELETE CASCADE,
    uploader_id UUID NOT NULL,
    position SMALLINT NOT NULL DEFAULT 0 CHECK (position >= 0),
    kind VARCHAR(16) NOT NULL CHECK (kind IN ('image', 'file', 'voice', 'video_note')),
    object_key TEXT NOT NULL,
    thumb_key TEXT,
    file_name TEXT NOT NULL,
    mime_type VARCHAR(128) NOT NULL,
    size_bytes BIGINT NOT NULL CHECK (size_bytes > 0),
    width INT,
    height INT,
    blur_data TEXT,
    is_spoiler BOOLEAN NOT NULL DEFAULT FALSE,
    duration_ms INT,
    waveform SMALLINT[],
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_message_attachments_message
    ON message_attachments (message_id, position)
    WHERE message_id IS NOT NULL;

CREATE INDEX idx_message_attachments_pending
    ON message_attachments (uploader_id, created_at DESC)
    WHERE message_id IS NULL;
