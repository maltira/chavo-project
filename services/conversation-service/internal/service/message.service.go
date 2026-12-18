package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/maltira/chavo-project-backend/proto/media"
	"github.com/maltira/chavo-project-backend/services/conversation-service/internal/apperror"
	"github.com/maltira/chavo-project-backend/services/conversation-service/internal/client/userclient"
	"github.com/maltira/chavo-project-backend/services/conversation-service/internal/events"
	"github.com/maltira/chavo-project-backend/services/conversation-service/internal/models"
	"github.com/maltira/chavo-project-backend/services/conversation-service/internal/repository"
	"github.com/maltira/chavo-project-backend/services/conversation-service/pkg/crypto"
)

const maxMessageLength = 4096

type SendMessageInput struct {
	ConversationID   *uuid.UUID
	RecipientID      *uuid.UUID
	Content          string
	ReplyToMessageID *uuid.UUID
	// Entities - форматирование текста; смещения в единицах UTF-16
	Entities []models.Entity
	// IsSilent - отправить без звука (без уведомления и звука у получателей)
	IsSilent bool
	// LinkPreview - OpenGraph-превью ссылки, сформированное шлюзом
	LinkPreview *models.LinkPreview
	// AttachmentIDs - id предварительно загруженных вложений (до media.MaxAttachmentsPerMessage)
	AttachmentIDs []uuid.UUID
	// SpoilerAttachmentIDs - id вложений из AttachmentIDs, которые отправляются под спойлером
	SpoilerAttachmentIDs []uuid.UUID
}

// ListMessagesQuery - параметры постраничного чтения истории; задаётся не более одного курсора
type ListMessagesQuery struct {
	Before *uuid.UUID
	After  *uuid.UUID
	Around *uuid.UUID
	Limit  int
}

type MessageService interface {
	AdminDeleteAttachment(ctx context.Context, actorID, attachmentID uuid.UUID) error
	Send(ctx context.Context, senderID uuid.UUID, in SendMessageInput) (*models.Message, error)
	List(ctx context.Context, userID, convID uuid.UUID, before *uuid.UUID, limit int) ([]models.Message, error)
	ListPage(ctx context.Context, userID, convID uuid.UUID, q ListMessagesQuery) (*models.MessagePage, error)
	// Edit заменяет текст, форматирование и (опционально) превью ссылки целиком
	Edit(ctx context.Context, userID, messageID uuid.UUID, content string, entities []models.Entity, linkPreview ...*models.LinkPreview) (*models.Message, error)
	Get(ctx context.Context, userID, messageID uuid.UUID) (*models.Message, error)
	Delete(ctx context.Context, userID, messageID uuid.UUID) error
	DeleteBatch(ctx context.Context, userID uuid.UUID, messageIDs []uuid.UUID) error
	MarkRead(ctx context.Context, userID, convID, messageID uuid.UUID) error
	Forward(ctx context.Context, userID uuid.UUID, in ForwardInput) ([]ForwardResult, error)
	Readers(ctx context.Context, userID, convID, messageID uuid.UUID) ([]uuid.UUID, error)
	// ListUnreadMentions возвращает id непрочитанных сообщений с упоминанием userID
	ListUnreadMentions(ctx context.Context, userID, convID uuid.UUID, limit int) ([]uuid.UUID, error)

	// закреплённые сообщения: scope all - для всех (в группе только админы), me - только для себя (личный чат);
	// закреп удалённого сообщения снимается вместе с ним. В личном чате UnpinMessage all снимает и мой личный
	// закреп, me при общем закрепе оставляет сообщение закреплённым у собеседника
	PinMessage(ctx context.Context, userID, convID, messageID uuid.UUID, scope string) (*models.PinnedMessage, error)
	UnpinMessage(ctx context.Context, userID, convID, messageID uuid.UUID, scope string) error
	// ListPins - новые сверху; только сообщения, которые участник видит
	ListPins(ctx context.Context, userID, convID uuid.UUID) ([]models.PinnedMessage, error)

	// реакции на сообщения: добавить или снять свою реакцию
	AddReaction(ctx context.Context, userID, messageID uuid.UUID, emoji string) ([]models.ReactionSummary, error)
	RemoveReaction(ctx context.Context, userID, messageID uuid.UUID, emoji string) ([]models.ReactionSummary, error)

	// вложения сообщений (фото, альбомы, файлы)
	CreateAttachment(ctx context.Context, uploaderID uuid.UUID, in CreateAttachmentInput) (*models.Attachment, error)
	GetAttachment(ctx context.Context, viewerID, attachmentID uuid.UUID) (*models.Attachment, error)
	GetAttachmentInternal(ctx context.Context, attachmentID uuid.UUID) (*models.Attachment, error)
	DeletePendingAttachment(ctx context.Context, uploaderID, attachmentID uuid.UUID) (string, *string, error)
	ListConversationAttachments(ctx context.Context, userID, convID uuid.UUID, kind string, beforeID *uuid.UUID, limit int) ([]models.ConversationAttachment, *uuid.UUID, error)
}

type messageService struct {
	db          *repository.DB
	convs       repository.ConversationRepository
	msgs        repository.MessageRepository
	pins        repository.PinRepository
	reactions   repository.ReactionRepository
	attachments repository.AttachmentRepository
	outbox      repository.OutboxRepository
	users       userclient.Client
	cipher      *crypto.Cipher
	log         *zap.Logger
}

func NewMessageService(
	db *repository.DB,
	convs repository.ConversationRepository,
	msgs repository.MessageRepository,
	pins repository.PinRepository,
	reactions repository.ReactionRepository,
	outbox repository.OutboxRepository,
	users userclient.Client,
	cipher *crypto.Cipher,
	log *zap.Logger,
) MessageService {
	return &messageService{
		db: db, convs: convs, msgs: msgs, pins: pins, reactions: reactions,
		attachments: repository.NewAttachmentRepository(),
		outbox:      outbox, users: users, cipher: cipher, log: log,
	}
}

func validateContent(content string) error {
	if strings.TrimSpace(content) == "" || utf8.RuneCountInString(content) > maxMessageLength {
		return apperror.ErrIncorrectData
	}
	return nil
}

func validateOptionalContent(content string) error {
	if utf8.RuneCountInString(content) > maxMessageLength {
		return apperror.ErrIncorrectData
	}
	return nil
}

func directKey(a, b uuid.UUID) string {
	sa, sb := a.String(), b.String()
	if sa > sb {
		sa, sb = sb, sa
	}
	return sa + ":" + sb
}

func (s *messageService) publish(ctx context.Context, q repository.DBTX, topic string, convID uuid.UUID, eventType string, payload any) error {
	return s.outbox.Insert(ctx, q, topic, convID.String(), events.NewEvent(eventType, payload))
}

// toModel расшифровывает запись; у удалённых сообщений content = nil.
func (s *messageService) toModel(rec *repository.MessageRecord) (*models.Message, error) {
	return recordToModel(s.cipher, rec)
}

func encryptEntities(c *crypto.Cipher, entities []models.Entity) ([]byte, error) {
	if len(entities) == 0 {
		return nil, nil
	}
	raw, err := json.Marshal(entities)
	if err != nil {
		return nil, fmt.Errorf("marshal entities: %w", err)
	}
	return c.Encrypt(raw)
}

func decryptEntities(c *crypto.Cipher, enc []byte, legacy []models.Entity) ([]models.Entity, error) {
	if len(enc) == 0 {
		return legacy, nil
	}
	plain, err := c.Decrypt(enc)
	if err != nil {
		return nil, err
	}
	var out []models.Entity
	if err := json.Unmarshal(plain, &out); err != nil {
		return nil, fmt.Errorf("unmarshal entities: %w", err)
	}
	return out, nil
}

func encryptLinkPreview(c *crypto.Cipher, lp *models.LinkPreview) ([]byte, error) {
	if lp == nil {
		return nil, nil
	}
	raw, err := json.Marshal(lp)
	if err != nil {
		return nil, fmt.Errorf("marshal link preview: %w", err)
	}
	return c.Encrypt(raw)
}

func decryptLinkPreview(c *crypto.Cipher, enc []byte) (*models.LinkPreview, error) {
	if len(enc) == 0 {
		return nil, nil
	}
	plain, err := c.Decrypt(enc)
	if err != nil {
		return nil, err
	}
	var out models.LinkPreview
	if err := json.Unmarshal(plain, &out); err != nil {
		return nil, fmt.Errorf("unmarshal link preview: %w", err)
	}
	return &out, nil
}

func recordToModel(c *crypto.Cipher, rec *repository.MessageRecord) (*models.Message, error) {
	m := &models.Message{
		ID:               rec.ID,
		ConversationID:   rec.ConversationID,
		SenderID:         rec.SenderID,
		ReplyToMessageID: rec.ReplyToMessageID,
		IsEdited:         rec.IsEdited,
		IsDeleted:        rec.DeletedAt != nil,
		Kind:             rec.Kind,
		SystemEvent:      rec.SystemEvent,
		TargetID:         rec.TargetID,
		CreatedAt:        rec.CreatedAt,
		UpdatedAt:        rec.UpdatedAt,

		IsForwarded:         rec.IsForwarded,
		ForwardedFromUserID: rec.ForwardedFromUserID,
		IsSilent:            rec.IsSilent,
	}
	if m.Kind == "" {
		m.Kind = models.MessageUser
	}
	// у системного и удалённого сообщения текста, разметки и превью нет
	if rec.DeletedAt == nil && rec.Kind != models.MessageSystem {
		var err error
		if len(rec.ContentEnc) > 0 {
			plain, decErr := c.Decrypt(rec.ContentEnc)
			if decErr != nil {
				return nil, decErr
			}
			text := string(plain)
			m.Content = &text
		} else {
			// сообщение только с вложениями без подписи: пустая строка (nil - признак удалённого)
			empty := ""
			m.Content = &empty
		}

		if m.Entities, err = decryptEntities(c, rec.EntitiesEnc, rec.Entities); err != nil {
			return nil, err
		}
		if m.LinkPreview, err = decryptLinkPreview(c, rec.LinkPreviewEnc); err != nil {
			return nil, err
		}
	}
	return m, nil
}

func (s *messageService) Send(ctx context.Context, senderID uuid.UUID, in SendMessageInput) (*models.Message, error) {
	if (in.ConversationID == nil) == (in.RecipientID == nil) {
		return nil, apperror.ErrIncorrectData
	}
	attIDs := uniqueIDs(in.AttachmentIDs)
	if len(attIDs) > media.MaxAttachmentsPerMessage {
		return nil, apperror.ErrIncorrectData
	}
	hasAttachments := len(attIDs) > 0
	if hasAttachments {
		if err := validateOptionalContent(in.Content); err != nil {
			return nil, err
		}
	} else {
		if err := validateContent(in.Content); err != nil {
			return nil, err
		}
	}
	hasText := strings.TrimSpace(in.Content) != ""
	var (
		entities    []models.Entity
		linkPreview *models.LinkPreview
		err         error
	)
	if hasText {
		entities, err = normalizeEntities(in.Content, in.Entities)
		if err != nil {
			return nil, err
		}
		linkPreview, err = validateLinkPreview(in.LinkPreview)
		if err != nil {
			return nil, err
		}
	} else {
		in.Content = ""
		entities = []models.Entity{}
	}
	mentionedIDs := extractMentionUserIDs(entities)

	// Сетевые проверки user-service выполняются до транзакции. Себе («Избранное») писать можно всегда:
	// проверять существование и блокировки не с кем.
	var peerID uuid.UUID
	if in.RecipientID != nil && *in.RecipientID != senderID {
		peerID = *in.RecipientID
		exists, err := s.users.UserExists(ctx, peerID)
		if err != nil {
			return nil, err
		}
		if !exists {
			return nil, apperror.ErrUserNotFound
		}
	} else if in.ConversationID != nil {
		access, err := s.convs.Access(ctx, s.db.Q(), *in.ConversationID, senderID)
		if err != nil {
			return nil, err
		}
		if access.Type == models.ConversationDirect && access.PeerID != nil {
			peerID = *access.PeerID
		}
	}
	if peerID != uuid.Nil {
		if err := s.users.CheckMessagingAllowed(ctx, senderID, peerID); err != nil {
			return nil, err
		}
	}

	var enc []byte
	if hasText {
		enc, err = s.cipher.Encrypt([]byte(in.Content))
		if err != nil {
			return nil, err
		}
	}
	entitiesEnc, err := encryptEntities(s.cipher, entities)
	if err != nil {
		return nil, err
	}
	linkPreviewEnc, err := encryptLinkPreview(s.cipher, linkPreview)
	if err != nil {
		return nil, err
	}

	var result *models.Message
	err = s.db.WithTx(ctx, func(tx repository.DBTX) error {
		convID, err := s.resolveConversation(ctx, tx, senderID, in)
		if err != nil {
			return err
		}

		if _, err = s.convs.Access(ctx, tx, convID, senderID); err != nil {
			return err
		}

		if in.ReplyToMessageID != nil {
			reply, err := s.msgs.FindByID(ctx, tx, *in.ReplyToMessageID)
			// на системное сообщение не отвечают
			if err != nil || reply.ConversationID != convID || reply.Kind == models.MessageSystem {
				return apperror.ErrInvalidReply
			}
		}

		rec := &repository.MessageRecord{
			ConversationID:   convID,
			SenderID:         senderID,
			ContentEnc:       enc,
			ReplyToMessageID: in.ReplyToMessageID,
			EntitiesEnc:      entitiesEnc,
			IsSilent:         in.IsSilent,
			LinkPreviewEnc:   linkPreviewEnc,
			HasAttachments:   hasAttachments,
		}
		if err = s.msgs.Create(ctx, tx, rec); err != nil {
			return err
		}
		spoilerSet := make(map[uuid.UUID]bool, len(in.SpoilerAttachmentIDs))
		for _, sid := range in.SpoilerAttachmentIDs {
			spoilerSet[sid] = true
		}
		boundAttachments, err := s.attachments.BindToMessage(ctx, tx, senderID, convID, rec.ID, attIDs, spoilerSet)
		if err != nil {
			return err
		}
		if len(mentionedIDs) > 0 {
			if err = s.msgs.ReplaceMentions(ctx, tx, rec.ID, convID, rec.CreatedAt, mentionedIDs); err != nil {
				return err
			}
		}
		if err = s.convs.TouchLastMessage(ctx, tx, convID, rec.CreatedAt); err != nil {
			return err
		}

		memberIDs, err := s.convs.MemberIDs(ctx, tx, convID)
		if err != nil {
			return err
		}
		payload := events.MessageCreatedPayload{
			ConversationID:   convID,
			MessageID:        rec.ID,
			SenderID:         senderID,
			ReplyToMessageID: in.ReplyToMessageID,
			CreatedAt:        rec.CreatedAt,
			MemberIDs:        memberIDs,
			ContentEnc:       enc,
			Kind:             models.MessageUser,
			EntitiesEnc:      entitiesEnc,
			IsSilent:         in.IsSilent,
			LinkPreviewEnc:   linkPreviewEnc,
			Attachments:      boundAttachments,
		}
		if !hasText {
			empty := ""
			payload.Content = &empty
		}
		if err = s.publish(ctx, tx, events.TopicMessageEvents, convID, events.TypeMessageCreated, payload); err != nil {
			return err
		}

		content := in.Content
		result = &models.Message{
			ID: rec.ID, ConversationID: convID, SenderID: senderID, Content: &content, Kind: models.MessageUser,
			ReplyToMessageID: in.ReplyToMessageID, CreatedAt: rec.CreatedAt, Entities: entities, IsSilent: in.IsSilent,
			LinkPreview: linkPreview, Attachments: boundAttachments,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// resolveConversation возвращает id существующей conversation или лениво создаёт direct;
// direct с самим собой («Избранное») - ключ <id>:<id> и одна строка участника
func (s *messageService) resolveConversation(ctx context.Context, tx repository.DBTX, senderID uuid.UUID, in SendMessageInput) (uuid.UUID, error) {
	if in.ConversationID != nil {
		return *in.ConversationID, nil
	}

	convID, created, err := s.convs.CreateDirectIfAbsent(ctx, tx, directKey(senderID, *in.RecipientID))
	if err != nil {
		return uuid.Nil, err
	}
	if !created {
		return convID, nil
	}

	for _, uid := range []uuid.UUID{senderID, *in.RecipientID} {
		if err = s.convs.AddMember(ctx, tx, convID, uid, models.RoleAdmin); err != nil {
			return uuid.Nil, err
		}
	}
	memberIDs, err := s.convs.MemberIDs(ctx, tx, convID)
	if err != nil {
		return uuid.Nil, err
	}
	err = s.publish(ctx, tx, events.TopicConversationEvents, convID, events.TypeConversationCreated, events.ConversationCreatedPayload{
		ConversationID:   convID,
		ConversationType: models.ConversationDirect,
		CreatedBy:        senderID,
		MemberIDs:        memberIDs,
	})
	return convID, err
}

func (s *messageService) List(ctx context.Context, userID, convID uuid.UUID, before *uuid.UUID, limit int) ([]models.Message, error) {
	page, err := s.ListPage(ctx, userID, convID, ListMessagesQuery{Before: before, Limit: limit})
	if err != nil {
		return nil, err
	}
	return page.Items, nil
}

func (s *messageService) ListPage(ctx context.Context, userID, convID uuid.UUID, query ListMessagesQuery) (*models.MessagePage, error) {
	cursors := 0
	if query.Before != nil {
		cursors++
	}
	if query.After != nil {
		cursors++
	}
	if query.Around != nil {
		cursors++
	}
	if cursors > 1 {
		return nil, apperror.ErrIncorrectData
	}
	limit := query.Limit
	if limit < 1 {
		limit = 50
	}

	q := s.db.Q()
	if _, err := s.convs.Access(ctx, q, convID, userID); err != nil {
		return nil, err
	}

	var (
		recs     []repository.MessageRecord
		hasOlder bool
		hasNewer bool
	)

	switch {
	case query.Around != nil:
		cur, err := s.msgs.FindVisible(ctx, q, *query.Around, userID)
		if err != nil || cur.ConversationID != convID {
			return nil, apperror.ErrNotFound
		}
		newerBudget := (limit - 1) / 2
		newer, err := s.msgs.ListAfter(ctx, q, convID, userID, *query.Around, newerBudget+1)
		if err != nil {
			return nil, err
		}
		if len(newer) > newerBudget {
			hasNewer = true
			newer = newer[:newerBudget]
		}
		// если новее целевого меньше половины окна, отдаём остаток бюджета под более старые сообщения
		olderBudget := limit - 1 - len(newer)
		older, err := s.msgs.List(ctx, q, convID, userID, query.Around, olderBudget+1)
		if err != nil {
			return nil, err
		}
		if len(older) > olderBudget {
			hasOlder = true
			older = older[:olderBudget]
		}
		recs = make([]repository.MessageRecord, 0, len(newer)+1+len(older))
		for i := len(newer) - 1; i >= 0; i-- {
			recs = append(recs, newer[i])
		}
		recs = append(recs, *cur)
		recs = append(recs, older...)

	case query.After != nil:
		cur, err := s.msgs.FindVisible(ctx, q, *query.After, userID)
		if err != nil || cur.ConversationID != convID {
			return nil, apperror.ErrIncorrectData
		}
		raw, err := s.msgs.ListAfter(ctx, q, convID, userID, *query.After, limit+1)
		if err != nil {
			return nil, err
		}
		if len(raw) > limit {
			hasNewer = true
			raw = raw[:limit]
		}
		// приводим к порядку от новых к старым, как в остальных режимах
		recs = make([]repository.MessageRecord, len(raw))
		for i := range raw {
			recs[len(raw)-1-i] = raw[i]
		}
		hasOlder = len(recs) > 0

	default:
		if query.Before != nil {
			cur, err := s.msgs.FindVisible(ctx, q, *query.Before, userID)
			if err != nil || cur.ConversationID != convID {
				return nil, apperror.ErrIncorrectData
			}
		}
		raw, err := s.msgs.List(ctx, q, convID, userID, query.Before, limit+1)
		if err != nil {
			return nil, err
		}
		if len(raw) > limit {
			hasOlder = true
			raw = raw[:limit]
		}
		recs = raw
		hasNewer = query.Before != nil && len(recs) > 0
	}

	items := make([]models.Message, 0, len(recs))
	for i := range recs {
		m, err := s.toModel(&recs[i])
		if err != nil {
			return nil, err
		}
		items = append(items, *m)
	}
	if err := s.attachReactions(ctx, q, items, userID); err != nil {
		return nil, err
	}
	if err := s.attachMedia(ctx, q, items); err != nil {
		return nil, err
	}
	return &models.MessagePage{Items: items, HasOlder: hasOlder, HasNewer: hasNewer}, nil
}

func (s *messageService) Edit(ctx context.Context, userID, messageID uuid.UUID, content string, entities []models.Entity, linkPreviewIn ...*models.LinkPreview) (*models.Message, error) {
	if err := validateOptionalContent(content); err != nil {
		return nil, err
	}
	hasText := strings.TrimSpace(content) != ""
	var (
		linkPreview *models.LinkPreview
		err         error
	)
	if hasText {
		entities, err = normalizeEntities(content, entities)
		if err != nil {
			return nil, err
		}
		var rawPreview *models.LinkPreview
		if len(linkPreviewIn) > 0 {
			rawPreview = linkPreviewIn[0]
		}
		linkPreview, err = validateLinkPreview(rawPreview)
		if err != nil {
			return nil, err
		}
	} else {
		content = ""
		entities = []models.Entity{}
	}
	mentionedIDs := extractMentionUserIDs(entities)
	var enc []byte
	if hasText {
		enc, err = s.cipher.Encrypt([]byte(content))
		if err != nil {
			return nil, err
		}
	}
	entitiesEnc, err := encryptEntities(s.cipher, entities)
	if err != nil {
		return nil, err
	}
	linkPreviewEnc, err := encryptLinkPreview(s.cipher, linkPreview)
	if err != nil {
		return nil, err
	}

	var result *models.Message
	err = s.db.WithTx(ctx, func(tx repository.DBTX) error {
		rec, err := s.msgs.FindByID(ctx, tx, messageID)
		if err != nil {
			return err
		}
		if _, err = s.convs.Access(ctx, tx, rec.ConversationID, userID); err != nil {
			return err
		}
		if _, err = s.msgs.FindVisible(ctx, tx, messageID, userID); err != nil {
			return err
		}
		// системное сообщение не правится: у него нет текста; пересланное - копия чужого текста
		if rec.SenderID != userID || rec.Kind == models.MessageSystem || rec.IsForwarded {
			return apperror.ErrForbidden
		}
		if rec.DeletedAt != nil {
			return apperror.ErrMessageDeleted
		}
		// очистить подпись до пустой строки можно только у сообщения с вложениями
		if !hasText && !rec.HasAttachments {
			return apperror.ErrIncorrectData
		}

		updatedAt, err := s.msgs.Update(ctx, tx, messageID, enc, entitiesEnc, linkPreviewEnc)
		if err != nil {
			return err
		}
		if err = s.msgs.ReplaceMentions(ctx, tx, messageID, rec.ConversationID, rec.CreatedAt, mentionedIDs); err != nil {
			return err
		}
		memberIDs, err := s.convs.MemberIDs(ctx, tx, rec.ConversationID)
		if err != nil {
			return err
		}
		// когда entities/link_preview очищены, в outbox уходит пустой срез / nil; иначе - шифртекст
		var plainEntities []models.Entity
		if len(entitiesEnc) == 0 {
			plainEntities = []models.Entity{}
		}
		updPayload := events.MessageUpdatedPayload{
			ConversationID: rec.ConversationID,
			MessageID:      messageID,
			SenderID:       userID,
			UpdatedAt:      *updatedAt,
			MemberIDs:      memberIDs,
			ContentEnc:     enc,
			EntitiesEnc:    entitiesEnc,
			Entities:       plainEntities,
			LinkPreviewEnc: linkPreviewEnc,
		}
		if !hasText {
			empty := ""
			updPayload.Content = &empty
		}
		if err = s.publish(ctx, tx, events.TopicMessageEvents, rec.ConversationID, events.TypeMessageUpdated, updPayload); err != nil {
			return err
		}

		byMsg, err := s.reactions.ListByMessages(ctx, tx, []uuid.UUID{messageID}, userID)
		if err != nil {
			return err
		}
		attsByMsg, err := s.attachments.ListByMessages(ctx, tx, []uuid.UUID{messageID})
		if err != nil {
			return err
		}
		result = &models.Message{
			ID: rec.ID, ConversationID: rec.ConversationID, SenderID: rec.SenderID, Content: &content,
			ReplyToMessageID: rec.ReplyToMessageID, IsEdited: true, CreatedAt: rec.CreatedAt, UpdatedAt: updatedAt,
			Entities: entities, IsSilent: rec.IsSilent, Reactions: byMsg[messageID], LinkPreview: linkPreview,
			Attachments: attsByMsg[messageID],
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// Get отдаёт одно сообщение: видимое участнику или цель reply из видимого ему сообщения.
func (s *messageService) Get(ctx context.Context, userID, messageID uuid.UUID) (*models.Message, error) {
	q := s.db.Q()
	rec, err := s.msgs.FindForViewer(ctx, q, messageID, userID)
	if err != nil {
		return nil, err
	}
	m, err := s.toModel(rec)
	if err != nil {
		return nil, err
	}
	if !m.IsDeleted {
		byMsg, err := s.reactions.ListByMessages(ctx, q, []uuid.UUID{m.ID}, userID)
		if err != nil {
			return nil, err
		}
		m.Reactions = byMsg[m.ID]
		attsByMsg, err := s.attachments.ListByMessages(ctx, q, []uuid.UUID{m.ID})
		if err != nil {
			return nil, err
		}
		m.Attachments = attsByMsg[m.ID]
	}
	return m, nil
}

func (s *messageService) Delete(ctx context.Context, userID, messageID uuid.UUID) error {
	return s.db.WithTx(ctx, func(tx repository.DBTX) error {
		rec, err := s.msgs.FindByID(ctx, tx, messageID)
		if err != nil {
			return err
		}
		access, err := s.convs.Access(ctx, tx, rec.ConversationID, userID)
		if err != nil {
			return err
		}
		if _, err = s.msgs.FindVisible(ctx, tx, messageID, userID); err != nil {
			return err
		}

		// Чужие сообщения удалять может только admin группы; в direct — только автор.
		isAuthor := rec.SenderID == userID
		isGroupAdmin := access.Type == models.ConversationGroup && access.Role == models.RoleAdmin
		if (!isAuthor && !isGroupAdmin) || rec.Kind == models.MessageSystem {
			return apperror.ErrForbidden
		}

		return s.deleteMessageTx(ctx, tx, rec, userID)
	})
}

func (s *messageService) deleteMessageTx(ctx context.Context, tx repository.DBTX, rec *repository.MessageRecord, userID uuid.UUID) error {
	messageID := rec.ID
	deleted, err := s.msgs.SoftDelete(ctx, tx, messageID)
	if err != nil || !deleted {
		return err // повторное удаление идемпотентно и не порождает событие
	}
	if err = s.outbox.ScrubMessageContent(ctx, tx, messageID); err != nil {
		return err
	}
	if err = s.reactions.DeleteByMessage(ctx, tx, messageID); err != nil {
		return err
	}
	if err = s.msgs.DeleteMentionsByMessage(ctx, tx, messageID); err != nil {
		return err
	}
	// удалённое сообщение не остаётся закреплённым ни у кого
	owners, err := s.pins.DeleteForMessage(ctx, tx, messageID)
	if err != nil {
		return err
	}
	if len(owners) > 0 {
		if err = s.publishPinsChanged(ctx, tx, rec.ConversationID, owners); err != nil {
			return err
		}
	}
	memberIDs, err := s.convs.MemberIDs(ctx, tx, rec.ConversationID)
	if err != nil {
		return err
	}
	return s.publish(ctx, tx, events.TopicMessageEvents, rec.ConversationID, events.TypeMessageDeleted, events.MessageDeletedPayload{
		ConversationID: rec.ConversationID,
		MessageID:      messageID,
		DeletedBy:      userID,
		MemberIDs:      memberIDs,
	})
}

// DeleteBatch мягко удаляет до maxForwardMessages сообщений одного чата в одной транзакции:
// если хотя бы одно недоступно или запрещено - откатывается всё целиком
func (s *messageService) DeleteBatch(ctx context.Context, userID uuid.UUID, messageIDs []uuid.UUID) error {
	ids := uniqueIDs(messageIDs)
	if len(ids) == 0 || len(ids) > maxForwardMessages {
		return apperror.ErrIncorrectData
	}

	return s.db.WithTx(ctx, func(tx repository.DBTX) error {
		var convID uuid.UUID
		var access *repository.Access
		for _, id := range ids {
			rec, err := s.msgs.FindByID(ctx, tx, id)
			if err != nil {
				return err
			}
			if convID == uuid.Nil {
				convID = rec.ConversationID
				access, err = s.convs.Access(ctx, tx, convID, userID)
				if err != nil {
					return err
				}
			} else if rec.ConversationID != convID {
				return apperror.ErrIncorrectData
			}
			if _, err = s.msgs.FindVisible(ctx, tx, id, userID); err != nil {
				return err
			}
			isAuthor := rec.SenderID == userID
			isGroupAdmin := access.Type == models.ConversationGroup && access.Role == models.RoleAdmin
			if (!isAuthor && !isGroupAdmin) || rec.Kind == models.MessageSystem {
				return apperror.ErrForbidden
			}
		}

		memberIDs, err := s.convs.MemberIDs(ctx, tx, convID)
		if err != nil {
			return err
		}
		var pinOwners []*uuid.UUID
		for _, id := range ids {
			deleted, err := s.msgs.SoftDelete(ctx, tx, id)
			if err != nil {
				return err
			}
			if !deleted {
				continue
			}
			if err = s.outbox.ScrubMessageContent(ctx, tx, id); err != nil {
				return err
			}
			if err = s.reactions.DeleteByMessage(ctx, tx, id); err != nil {
				return err
			}
			if err = s.msgs.DeleteMentionsByMessage(ctx, tx, id); err != nil {
				return err
			}
			owners, err := s.pins.DeleteForMessage(ctx, tx, id)
			if err != nil {
				return err
			}
			pinOwners = append(pinOwners, owners...)
			if err = s.publish(ctx, tx, events.TopicMessageEvents, convID, events.TypeMessageDeleted, events.MessageDeletedPayload{
				ConversationID: convID,
				MessageID:      id,
				DeletedBy:      userID,
				MemberIDs:      memberIDs,
			}); err != nil {
				return err
			}
		}
		if len(pinOwners) > 0 {
			if err = s.publishPinsChanged(ctx, tx, convID, pinOwners); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *messageService) MarkRead(ctx context.Context, userID, convID, messageID uuid.UUID) error {
	return s.db.WithTx(ctx, func(tx repository.DBTX) error {
		if _, err := s.convs.Access(ctx, tx, convID, userID); err != nil {
			return err
		}
		rec, err := s.msgs.FindVisible(ctx, tx, messageID, userID)
		if err != nil || rec.ConversationID != convID {
			return apperror.ErrNotFound
		}

		moved, prev, err := s.msgs.SetReadCursor(ctx, tx, convID, userID, messageID)
		if err != nil || !moved {
			return err // курсор уже дальше — ничего не меняем
		}
		authors, err := s.msgs.AuthorsBetween(ctx, tx, convID, prev, messageID, userID)
		if err != nil {
			return err
		}
		return s.publish(ctx, tx, events.TopicMessageEvents, convID, events.TypeMessageRead, events.MessageReadPayload{
			ConversationID: convID,
			ReaderID:       userID,
			MessageID:      messageID,
			AuthorIDs:      authors,
		})
	})
}

func (s *messageService) Readers(ctx context.Context, userID, convID, messageID uuid.UUID) ([]uuid.UUID, error) {
	q := s.db.Q()
	if _, err := s.convs.Access(ctx, q, convID, userID); err != nil {
		return nil, err
	}
	rec, err := s.msgs.FindVisible(ctx, q, messageID, userID)
	if err != nil || rec.ConversationID != convID {
		return nil, apperror.ErrNotFound
	}
	return s.msgs.ListReaders(ctx, q, convID, messageID)
}

func (s *messageService) ListUnreadMentions(ctx context.Context, userID, convID uuid.UUID, limit int) ([]uuid.UUID, error) {
	if limit < 1 || limit > 100 {
		limit = 50
	}
	q := s.db.Q()
	if _, err := s.convs.Access(ctx, q, convID, userID); err != nil {
		return nil, err
	}
	return s.msgs.ListUnreadMentions(ctx, q, convID, userID, limit)
}
