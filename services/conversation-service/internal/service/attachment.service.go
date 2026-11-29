package service

import (
	"context"
	"strings"

	"github.com/google/uuid"

	"github.com/maltira/chavo-project-backend/proto/media"
	"github.com/maltira/chavo-project-backend/services/conversation-service/internal/apperror"
	"github.com/maltira/chavo-project-backend/services/conversation-service/internal/models"
	"github.com/maltira/chavo-project-backend/services/conversation-service/internal/repository"
)

// CreateAttachmentInput - метаданные загруженного в MinIO вложения до привязки к сообщению
type CreateAttachmentInput struct {
	Kind       string
	ObjectKey  string
	ThumbKey   *string
	FileName   string
	MimeType   string
	SizeBytes  int64
	Width      *int
	Height     *int
	BlurData   *string
	DurationMs *int
	Waveform   []int
}

const maxBlurDataLen = 4096

func (s *messageService) CreateAttachment(ctx context.Context, uploaderID uuid.UUID, in CreateAttachmentInput) (*models.Attachment, error) {
	if !media.ValidAttachmentKind(in.Kind) || !media.ValidAttachmentKey(in.ObjectKey) || in.SizeBytes <= 0 {
		return nil, apperror.ErrIncorrectData
	}
	if in.ThumbKey != nil && *in.ThumbKey != "" && !media.ValidAttachmentKey(*in.ThumbKey) {
		return nil, apperror.ErrIncorrectData
	}
	var blurData *string
	if in.BlurData != nil && *in.BlurData != "" {
		v := strings.TrimSpace(*in.BlurData)
		if len(v) > maxBlurDataLen || !strings.HasPrefix(v, "data:image/jpeg;base64,") {
			return nil, apperror.ErrIncorrectData
		}
		blurData = &v
	}
	var durationMs *int
	if in.DurationMs != nil {
		d := *in.DurationMs
		maxDur := media.MaxVoiceDurationMs
		if in.Kind == media.AttachmentKindVideoNote {
			maxDur = media.MaxVideoNoteDurationMs
		}
		if d < 0 || d > maxDur {
			return nil, apperror.ErrIncorrectData
		}
		durationMs = &d
	}
	var waveform []int
	if len(in.Waveform) > 0 {
		if len(in.Waveform) > media.MaxVoiceWaveformSamples {
			return nil, apperror.ErrIncorrectData
		}
		waveform = make([]int, len(in.Waveform))
		for i, v := range in.Waveform {
			if v < 0 {
				v = 0
			} else if v > 100 {
				v = 100
			}
			waveform[i] = v
		}
	}
	mimeType := strings.TrimSpace(in.MimeType)
	if mimeType == "" || len(mimeType) > 128 {
		return nil, apperror.ErrIncorrectData
	}
	fileName := media.SanitizeFileName(in.FileName)
	att := models.Attachment{
		Kind:       in.Kind,
		ObjectKey:  in.ObjectKey,
		ThumbKey:   in.ThumbKey,
		FileName:   fileName,
		MimeType:   mimeType,
		SizeBytes:  in.SizeBytes,
		Width:      in.Width,
		Height:     in.Height,
		BlurData:   blurData,
		DurationMs: durationMs,
		Waveform:   waveform,
	}
	return s.attachments.Create(ctx, s.db.Q(), uploaderID, att)
}

func (s *messageService) GetAttachment(ctx context.Context, viewerID, attachmentID uuid.UUID) (*models.Attachment, error) {
	return s.attachments.FindForViewer(ctx, s.db.Q(), attachmentID, viewerID)
}

func (s *messageService) GetAttachmentInternal(ctx context.Context, attachmentID uuid.UUID) (*models.Attachment, error) {
	return s.attachments.FindInternal(ctx, s.db.Q(), attachmentID)
}

func (s *messageService) DeletePendingAttachment(ctx context.Context, uploaderID, attachmentID uuid.UUID) (string, *string, error) {
	return s.attachments.DeletePending(ctx, s.db.Q(), attachmentID, uploaderID)
}

func (s *messageService) ListConversationAttachments(ctx context.Context, userID, convID uuid.UUID, kind string, beforeID *uuid.UUID, limit int) ([]models.ConversationAttachment, *uuid.UUID, error) {
	if _, err := s.convs.Access(ctx, s.db.Q(), convID, userID); err != nil {
		return nil, nil, err
	}
	kind = strings.TrimSpace(kind)
	if kind != "" && !media.ValidAttachmentKind(kind) {
		return nil, nil, apperror.ErrIncorrectData
	}
	if limit <= 0 {
		limit = 40
	}
	if limit > 100 {
		limit = 100
	}
	rows, err := s.attachments.ListByConversation(ctx, s.db.Q(), convID, userID, kind, beforeID, limit+1)
	if err != nil {
		return nil, nil, err
	}
	var nextBefore *uuid.UUID
	if len(rows) > limit {
		rows = rows[:limit]
		lastID := rows[len(rows)-1].Attachment.ID
		nextBefore = &lastID
	}
	return rows, nextBefore, nil
}

func (s *messageService) attachMedia(ctx context.Context, q repository.DBTX, items []models.Message) error {
	ids := make([]uuid.UUID, 0, len(items))
	for i := range items {
		if !items[i].IsDeleted && items[i].Kind != models.MessageSystem {
			ids = append(ids, items[i].ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	byMsg, err := s.attachments.ListByMessages(ctx, q, ids)
	if err != nil {
		return err
	}
	for i := range items {
		if list := byMsg[items[i].ID]; len(list) > 0 {
			items[i].Attachments = list
		}
	}
	return nil
}
