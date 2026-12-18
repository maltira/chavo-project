package repository

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/maltira/chavo-project-backend/services/conversation-service/internal/apperror"
	"github.com/maltira/chavo-project-backend/services/conversation-service/internal/models"
)

type AttachmentRepository interface {
	Create(ctx context.Context, q DBTX, uploaderID uuid.UUID, att models.Attachment) (*models.Attachment, error)
	// BindToMessage привязывает загруженные пользователем вложения (message_id IS NULL) к сообщению в порядке ids
	BindToMessage(ctx context.Context, q DBTX, uploaderID, convID, messageID uuid.UUID, ids []uuid.UUID, spoilers map[uuid.UUID]bool) ([]models.Attachment, error)
	// CloneForMessage копирует метаданные вложений (с теми же ключами MinIO) в пересланное сообщение
	CloneForMessage(ctx context.Context, q DBTX, uploaderID, convID, messageID uuid.UUID, src []models.Attachment) ([]models.Attachment, error)
	// ListByMessages возвращает вложения для пачки сообщений, отсортированные по position
	ListByMessages(ctx context.Context, q DBTX, messageIDs []uuid.UUID) (map[uuid.UUID][]models.Attachment, error)
	// FindForViewer возвращает вложение, если пользователь его загрузил (pending) или имеет доступ к сообщению
	FindForViewer(ctx context.Context, q DBTX, attachmentID, viewerID uuid.UUID) (*models.Attachment, error)
	// FindInternal возвращает вложение по id, если оно pending или принадлежит неудалённому сообщению
	FindInternal(ctx context.Context, q DBTX, attachmentID uuid.UUID) (*models.Attachment, error)
	// DeletePending удаляет ещё не отправленное вложение владельца и возвращает ключи для очистки хранилища
	DeletePending(ctx context.Context, q DBTX, attachmentID, uploaderID uuid.UUID) (objectKey string, thumbKey *string, err error)
	// ListByConversation возвращает вложения чата (новые сверху), видимые участнику viewerID
	ListByConversation(ctx context.Context, q DBTX, convID, viewerID uuid.UUID, kind string, beforeID *uuid.UUID, limit int) ([]models.ConversationAttachment, error)
}

type attachmentRepository struct{}

func NewAttachmentRepository() AttachmentRepository {
	return &attachmentRepository{}
}

const attachmentColumns = `a.id, a.kind, a.object_key, a.thumb_key, a.file_name, a.mime_type, a.size_bytes, a.width, a.height, a.blur_data, a.is_spoiler, a.duration_ms, a.waveform`

func scanAttachment(row pgx.Row) (*models.Attachment, error) {
	var (
		a  models.Attachment
		wf []int16
	)
	if err := row.Scan(&a.ID, &a.Kind, &a.ObjectKey, &a.ThumbKey, &a.FileName, &a.MimeType, &a.SizeBytes, &a.Width, &a.Height, &a.BlurData, &a.IsSpoiler, &a.DurationMs, &wf); err != nil {
		return nil, err
	}
	if len(wf) > 0 {
		a.Waveform = make([]int, len(wf))
		for i, v := range wf {
			a.Waveform[i] = int(v)
		}
	}
	return &a, nil
}

func waveformArg(wf []int) []int16 {
	if len(wf) == 0 {
		return nil
	}
	out := make([]int16, len(wf))
	for i, v := range wf {
		out[i] = int16(v)
	}
	return out
}

func (r *attachmentRepository) Create(ctx context.Context, q DBTX, uploaderID uuid.UUID, att models.Attachment) (*models.Attachment, error) {
	var id uuid.UUID
	err := q.QueryRow(ctx,
		`INSERT INTO message_attachments (uploader_id, kind, object_key, thumb_key, file_name, mime_type, size_bytes, width, height, blur_data, duration_ms, waveform)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
		 RETURNING id`,
		uploaderID, att.Kind, att.ObjectKey, att.ThumbKey, att.FileName, att.MimeType, att.SizeBytes,
		att.Width, att.Height, att.BlurData, att.DurationMs, waveformArg(att.Waveform),
	).Scan(&id)
	if err != nil {
		return nil, fmt.Errorf("create attachment: %w", err)
	}
	att.ID = id
	return &att, nil
}

func (r *attachmentRepository) BindToMessage(ctx context.Context, q DBTX, uploaderID, convID, messageID uuid.UUID, ids []uuid.UUID, spoilers map[uuid.UUID]bool) ([]models.Attachment, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	bound := make([]models.Attachment, 0, len(ids))
	for pos, id := range ids {
		isSpoiler := spoilers[id]
		a, err := scanAttachment(q.QueryRow(ctx,
			`UPDATE message_attachments a
			 SET message_id = $3, conversation_id = $2, position = $4, is_spoiler = ($6 AND (a.kind = 'image' OR (a.kind = 'file' AND a.mime_type LIKE 'video/%')))
			 WHERE a.id = $1 AND a.uploader_id = $5 AND a.message_id IS NULL
			 RETURNING `+attachmentColumns,
			id, convID, messageID, pos, uploaderID, isSpoiler,
		))
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, apperror.ErrIncorrectData
			}
			return nil, fmt.Errorf("bind attachment: %w", err)
		}
		bound = append(bound, *a)
	}
	return bound, nil
}

func (r *attachmentRepository) CloneForMessage(ctx context.Context, q DBTX, uploaderID, convID, messageID uuid.UUID, src []models.Attachment) ([]models.Attachment, error) {
	if len(src) == 0 {
		return nil, nil
	}
	out := make([]models.Attachment, 0, len(src))
	for pos, att := range src {
		// копия не может вернуть ссылку на объект после удаления исходного вложения
		var sourceID uuid.UUID
		if err := q.QueryRow(ctx, `SELECT id FROM message_attachments WHERE id = $1 FOR KEY SHARE`, att.ID).Scan(&sourceID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, apperror.ErrNotFound
			}
			return nil, fmt.Errorf("lock source attachment: %w", err)
		}
		var id uuid.UUID
		err := q.QueryRow(ctx,
			`INSERT INTO message_attachments (message_id, conversation_id, uploader_id, position, kind, object_key, thumb_key, file_name, mime_type, size_bytes, width, height, blur_data, is_spoiler, duration_ms, waveform)
			 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)
			 RETURNING id`,
			messageID, convID, uploaderID, pos, att.Kind, att.ObjectKey, att.ThumbKey,
			att.FileName, att.MimeType, att.SizeBytes, att.Width, att.Height, att.BlurData, att.IsSpoiler, att.DurationMs, waveformArg(att.Waveform),
		).Scan(&id)
		if err != nil {
			return nil, fmt.Errorf("clone attachment: %w", err)
		}
		cloned := att
		cloned.ID = id
		out = append(out, cloned)
	}
	return out, nil
}

func (r *attachmentRepository) ListByMessages(ctx context.Context, q DBTX, messageIDs []uuid.UUID) (map[uuid.UUID][]models.Attachment, error) {
	res := make(map[uuid.UUID][]models.Attachment)
	if len(messageIDs) == 0 {
		return res, nil
	}
	rows, err := q.Query(ctx,
		`SELECT a.message_id, `+attachmentColumns+`
		 FROM message_attachments a
		 JOIN messages m ON m.id = a.message_id
		 WHERE a.message_id = ANY($1) AND m.deleted_at IS NULL
		 ORDER BY a.message_id, a.position ASC, a.id ASC`,
		messageIDs,
	)
	if err != nil {
		return nil, fmt.Errorf("list attachments: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var (
			msgID uuid.UUID
			a     models.Attachment
			wf    []int16
		)
		if err := rows.Scan(&msgID, &a.ID, &a.Kind, &a.ObjectKey, &a.ThumbKey, &a.FileName, &a.MimeType, &a.SizeBytes, &a.Width, &a.Height, &a.BlurData, &a.IsSpoiler, &a.DurationMs, &wf); err != nil {
			return nil, fmt.Errorf("scan attachment: %w", err)
		}
		if len(wf) > 0 {
			a.Waveform = make([]int, len(wf))
			for i, v := range wf {
				a.Waveform[i] = int(v)
			}
		}
		res[msgID] = append(res[msgID], a)
	}
	return res, rows.Err()
}

func (r *attachmentRepository) FindForViewer(ctx context.Context, q DBTX, attachmentID, viewerID uuid.UUID) (*models.Attachment, error) {
	a, err := scanAttachment(q.QueryRow(ctx,
		`SELECT `+attachmentColumns+`
		 FROM message_attachments a
		 LEFT JOIN messages m ON m.id = a.message_id
		 LEFT JOIN conversation_members cm ON cm.conversation_id = m.conversation_id AND cm.user_id = $2
		 WHERE a.id = $1
		   AND (
		        (a.message_id IS NULL AND a.uploader_id = $2)
		        OR (
		            m.id IS NOT NULL
		            AND m.deleted_at IS NULL
		            AND cm.user_id IS NOT NULL
		            AND (
		                `+visibleToMember+`
		                OR EXISTS (
		                    SELECT 1 FROM messages r
		                    WHERE r.reply_to_message_id = m.id AND r.conversation_id = m.conversation_id
		                      AND (cm.member_role = 'admin' OR r.created_at >= cm.joined_at)
		                      AND (cm.cleared_at IS NULL OR r.created_at > cm.cleared_at)
		                )
		            )
		        )
		   )`,
		attachmentID, viewerID,
	))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, apperror.ErrNotFound
		}
		return nil, fmt.Errorf("find attachment for viewer: %w", err)
	}
	return a, nil
}

func (r *attachmentRepository) FindInternal(ctx context.Context, q DBTX, attachmentID uuid.UUID) (*models.Attachment, error) {
	a, err := scanAttachment(q.QueryRow(ctx,
		`SELECT `+attachmentColumns+`
		 FROM message_attachments a
		 LEFT JOIN messages m ON m.id = a.message_id
		 WHERE a.id = $1
		   AND (a.message_id IS NULL OR (m.id IS NOT NULL AND m.deleted_at IS NULL))`,
		attachmentID,
	))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, apperror.ErrNotFound
		}
		return nil, fmt.Errorf("find attachment internal: %w", err)
	}
	return a, nil
}

func (r *attachmentRepository) DeletePending(ctx context.Context, q DBTX, attachmentID, uploaderID uuid.UUID) (string, *string, error) {
	var (
		objectKey string
		thumbKey  *string
	)
	err := q.QueryRow(ctx,
		`DELETE FROM message_attachments
		 WHERE id = $1 AND uploader_id = $2 AND message_id IS NULL
		 RETURNING object_key, thumb_key`,
		attachmentID, uploaderID,
	).Scan(&objectKey, &thumbKey)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", nil, apperror.ErrNotFound
		}
		return "", nil, fmt.Errorf("delete pending attachment: %w", err)
	}
	return objectKey, thumbKey, nil
}

func (r *attachmentRepository) ListByConversation(ctx context.Context, q DBTX, convID, viewerID uuid.UUID, kind string, beforeID *uuid.UUID, limit int) ([]models.ConversationAttachment, error) {
	rows, err := q.Query(ctx,
		`SELECT a.message_id, m.sender_id, m.created_at, `+attachmentColumns+`
		 FROM message_attachments a
		 JOIN messages m ON m.id = a.message_id
		 JOIN conversation_members cm ON cm.conversation_id = m.conversation_id AND cm.user_id = $2
		 WHERE a.conversation_id = $1
		   AND a.message_id IS NOT NULL
		   AND m.deleted_at IS NULL
		   AND `+visibleToMember+`
		   AND ($3 = '' OR a.kind = $3)
		   AND ($4::uuid IS NULL OR (m.created_at, a.position, a.id) < (
		        SELECT bm.created_at, ba.position, ba.id
		        FROM message_attachments ba
		        JOIN messages bm ON bm.id = ba.message_id
		        WHERE ba.id = $4 AND ba.conversation_id = $1
		   ))
		 ORDER BY m.created_at DESC, a.position DESC, a.id DESC
		 LIMIT $5`,
		convID, viewerID, kind, beforeID, limit,
	)
	if err != nil {
		return nil, fmt.Errorf("list conversation attachments: %w", err)
	}
	defer rows.Close()

	var out []models.ConversationAttachment
	for rows.Next() {
		var (
			item models.ConversationAttachment
			a    models.Attachment
			wf   []int16
		)
		if err := rows.Scan(
			&item.MessageID, &item.SenderID, &item.CreatedAt,
			&a.ID, &a.Kind, &a.ObjectKey, &a.ThumbKey, &a.FileName, &a.MimeType, &a.SizeBytes, &a.Width, &a.Height, &a.BlurData, &a.IsSpoiler, &a.DurationMs, &wf,
		); err != nil {
			return nil, fmt.Errorf("scan conversation attachment: %w", err)
		}
		if len(wf) > 0 {
			a.Waveform = make([]int, len(wf))
			for i, v := range wf {
				a.Waveform[i] = int(v)
			}
		}
		item.Attachment = a
		out = append(out, item)
	}
	return out, rows.Err()
}
