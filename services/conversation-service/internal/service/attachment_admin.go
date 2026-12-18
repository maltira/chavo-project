package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/maltira/chavo-project-backend/services/conversation-service/internal/apperror"
	"github.com/maltira/chavo-project-backend/services/conversation-service/internal/events"
	"github.com/maltira/chavo-project-backend/services/conversation-service/internal/models"
	"github.com/maltira/chavo-project-backend/services/conversation-service/internal/repository"
)

func (s *messageService) AdminDeleteAttachment(ctx context.Context, actorID, attachmentID uuid.UUID) error {
	return s.db.WithTx(ctx, func(tx repository.DBTX) error {
		var messageID *uuid.UUID
		err := tx.QueryRow(ctx, `SELECT message_id FROM message_attachments WHERE id = $1`, attachmentID).Scan(&messageID)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperror.ErrNotFound
		}
		if err != nil {
			return err
		}
		var record *repository.MessageRecord
		if messageID != nil {
			record, err = s.msgs.LockByID(ctx, tx, *messageID)
			if err != nil {
				return err
			}
		}
		var removed bool
		err = tx.QueryRow(ctx, `
			WITH removed AS (
				DELETE FROM message_attachments
				WHERE id = $1 AND message_id IS NOT DISTINCT FROM $2::uuid
				RETURNING object_key, thumb_key
			), queued AS (
				INSERT INTO admin_storage_cleanup_jobs (object_key)
				SELECT object_key FROM removed UNION SELECT thumb_key FROM removed WHERE thumb_key IS NOT NULL
				ON CONFLICT (object_key) DO NOTHING
			)
			SELECT EXISTS (SELECT 1 FROM removed)`, attachmentID, messageID).Scan(&removed)
		if err != nil {
			return fmt.Errorf("remove attachment and enqueue objects: %w", err)
		}
		if !removed {
			// вложение могло привязаться к сообщению после начального чтения
			return apperror.ErrIncorrectData
		}
		if record == nil || record.DeletedAt != nil {
			return nil
		}
		remaining, err := s.attachments.ListByMessages(ctx, tx, []uuid.UUID{record.ID})
		if err != nil {
			return err
		}
		attachments := remaining[record.ID]
		if len(attachments) == 0 && len(record.ContentEnc) == 0 {
			return s.deleteMessageTx(ctx, tx, record, actorID)
		}
		if attachments == nil {
			attachments = []models.Attachment{}
		}
		var updated time.Time
		if err := tx.QueryRow(ctx, `UPDATE messages SET has_attachments = $2, is_edited = TRUE,
			updated_at = clock_timestamp() WHERE id = $1 RETURNING updated_at`,
			record.ID, len(attachments) > 0).Scan(&updated); err != nil {
			return err
		}
		members, err := s.convs.MemberIDs(ctx, tx, record.ConversationID)
		if err != nil {
			return err
		}
		return s.publish(ctx, tx, events.TopicMessageEvents, record.ConversationID, events.TypeMessageUpdated, events.MessageUpdatedPayload{
			ConversationID: record.ConversationID, MessageID: record.ID, SenderID: record.SenderID,
			UpdatedAt: updated, MemberIDs: members, ContentEnc: record.ContentEnc,
			EntitiesEnc: record.EntitiesEnc, Entities: record.Entities, LinkPreviewEnc: record.LinkPreviewEnc,
			Attachments: &attachments,
		})
	})
}
