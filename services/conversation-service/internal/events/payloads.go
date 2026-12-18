package events

import (
	"time"

	"github.com/google/uuid"

	"github.com/maltira/chavo-project-backend/services/conversation-service/internal/models"
)

// MemberIDs нужны Gateway, чтобы определить получателей.
// Содержимое сообщений (content_enc, entities_enc, link_preview_enc): в outbox лежит шифртекст,
// publisher расшифровывает его перед отправкой в Kafka. В БД plaintext не попадает.

type ConversationCreatedPayload struct {
	ConversationID   uuid.UUID   `json:"conversation_id"`
	ConversationType string      `json:"conversation_type"`
	CreatedBy        uuid.UUID   `json:"created_by"`
	MemberIDs        []uuid.UUID `json:"member_ids"`
}

type MessageCreatedPayload struct {
	ConversationID   uuid.UUID   `json:"conversation_id"`
	MessageID        uuid.UUID   `json:"message_id"`
	SenderID         uuid.UUID   `json:"sender_id"`
	ReplyToMessageID *uuid.UUID  `json:"reply_to_message_id"`
	CreatedAt        time.Time   `json:"created_at"`
	MemberIDs        []uuid.UUID `json:"member_ids"`
	ContentEnc       []byte      `json:"content_enc,omitempty"`
	Content          *string     `json:"content,omitempty"`
	// Kind - user или system; у системного вместо текста SystemEvent и TargetID
	Kind        string     `json:"kind"`
	SystemEvent *string    `json:"system_event,omitempty"`
	TargetID    *uuid.UUID `json:"target_id,omitempty"`
	// пересланная копия: первый автор, null - автор скрыл имя
	IsForwarded         bool       `json:"is_forwarded,omitempty"`
	ForwardedFromUserID *uuid.UUID `json:"forwarded_from_user_id,omitempty"`
	// форматирование текста (в outbox хранится шифртекст EntitiesEnc)
	EntitiesEnc []byte          `json:"entities_enc,omitempty"`
	Entities    []models.Entity `json:"entities,omitempty"`
	// отправлено без звука
	IsSilent bool `json:"is_silent,omitempty"`
	// превью ссылки OpenGraph (в outbox хранится шифртекст LinkPreviewEnc)
	LinkPreviewEnc []byte              `json:"link_preview_enc,omitempty"`
	LinkPreview    *models.LinkPreview `json:"link_preview,omitempty"`
	// вложения сообщения (Gateway подменяет ключи на подписанные URL перед отправкой в WS)
	Attachments []models.Attachment `json:"attachments,omitempty"`
}

type MessageUpdatedPayload struct {
	ConversationID uuid.UUID   `json:"conversation_id"`
	MessageID      uuid.UUID   `json:"message_id"`
	SenderID       uuid.UUID   `json:"sender_id"`
	UpdatedAt      time.Time   `json:"updated_at"`
	MemberIDs      []uuid.UUID `json:"member_ids"`
	ContentEnc     []byte      `json:"content_enc,omitempty"`
	Content        *string     `json:"content,omitempty"`
	// новое форматирование целиком; при непустом списке в outbox лежит EntitiesEnc
	EntitiesEnc []byte          `json:"entities_enc,omitempty"`
	Entities    []models.Entity `json:"entities"`
	// новое превью целиком; при наличии в outbox лежит LinkPreviewEnc, иначе null
	LinkPreviewEnc []byte               `json:"link_preview_enc,omitempty"`
	LinkPreview    *models.LinkPreview  `json:"link_preview"`
	Attachments    *[]models.Attachment `json:"attachments,omitempty"`
}

type MessageDeletedPayload struct {
	ConversationID uuid.UUID   `json:"conversation_id"`
	MessageID      uuid.UUID   `json:"message_id"`
	DeletedBy      uuid.UUID   `json:"deleted_by"`
	MemberIDs      []uuid.UUID `json:"member_ids"`
}

// Курсор прочтения покрывает все сообщения от предыдущего курсора до MessageID включительно.
// AuthorIDs — их авторы (кроме читателя); Gateway уведомляет только их: галочки и список читателей видит автор.
type MessageReadPayload struct {
	ConversationID uuid.UUID   `json:"conversation_id"`
	ReaderID       uuid.UUID   `json:"reader_id"`
	MessageID      uuid.UUID   `json:"message_id"`
	AuthorIDs      []uuid.UUID `json:"author_ids"`
}

// Для событий участников MemberIDs — все, кого нужно уведомить (включая затронутого пользователя).

type ConversationUpdatedPayload struct {
	ConversationID uuid.UUID   `json:"conversation_id"`
	UpdatedBy      uuid.UUID   `json:"updated_by"`
	Fields         []string    `json:"fields"`
	TargetUserID   *uuid.UUID  `json:"target_user_id,omitempty"`
	MemberIDs      []uuid.UUID `json:"member_ids"`
}

// ForEveryone=false - личный чат удалён только у DeletedBy (MemberIDs - он сам): у собеседника чат остаётся
type ConversationDeletedPayload struct {
	ConversationID   uuid.UUID   `json:"conversation_id"`
	ConversationType string      `json:"conversation_type"`
	DeletedBy        uuid.UUID   `json:"deleted_by"`
	ForEveryone      bool        `json:"for_everyone"`
	MemberIDs        []uuid.UUID `json:"member_ids"`
}

type MemberAddedPayload struct {
	ConversationID uuid.UUID   `json:"conversation_id"`
	UserIDs        []uuid.UUID `json:"user_ids"`
	AddedBy        uuid.UUID   `json:"added_by"`
	MemberIDs      []uuid.UUID `json:"member_ids"`
}

type MemberRemovedPayload struct {
	ConversationID uuid.UUID   `json:"conversation_id"`
	UserID         uuid.UUID   `json:"user_id"`
	RemovedBy      uuid.UUID   `json:"removed_by"`
	Banned         bool        `json:"banned"`
	MemberIDs      []uuid.UUID `json:"member_ids"`
}

// AdminIDs — администраторы, которых нужно уведомить о новой заявке.
type JoinRequestCreatedPayload struct {
	ConversationID uuid.UUID   `json:"conversation_id"`
	RequestID      uuid.UUID   `json:"request_id"`
	UserID         uuid.UUID   `json:"user_id"`
	AdminIDs       []uuid.UUID `json:"admin_ids"`
}

// MemberIDs — участники после одобрения (включая вступившего).
type JoinRequestApprovedPayload struct {
	ConversationID uuid.UUID   `json:"conversation_id"`
	RequestID      uuid.UUID   `json:"request_id"`
	UserID         uuid.UUID   `json:"user_id"`
	ApprovedBy     uuid.UUID   `json:"approved_by"`
	MemberIDs      []uuid.UUID `json:"member_ids"`
}

// ChatSettingsUpdatedPayload - новое состояние личных настроек; MemberIDs - только сам участник
type ChatSettingsUpdatedPayload struct {
	ConversationID uuid.UUID   `json:"conversation_id"`
	UserID         uuid.UUID   `json:"user_id"`
	MutedUntil     *time.Time  `json:"muted_until"`
	ArchivedAt     *time.Time  `json:"archived_at"`
	PinnedAt       *time.Time  `json:"pinned_at"`
	MemberIDs      []uuid.UUID `json:"member_ids"`
}

// PinsChangedPayload: MemberIDs - все участники при общем закрепе, только владелец - при личном
type PinsChangedPayload struct {
	ConversationID uuid.UUID   `json:"conversation_id"`
	MemberIDs      []uuid.UUID `json:"member_ids"`
}

// HistoryClearedPayload - очистка истории чата у одного участника; MemberIDs - только он сам
type HistoryClearedPayload struct {
	ConversationID uuid.UUID   `json:"conversation_id"`
	UserID         uuid.UUID   `json:"user_id"`
	ClearedAt      time.Time   `json:"cleared_at"`
	MemberIDs      []uuid.UUID `json:"member_ids"`
}

// ReactionEventSummary - общая сводка по одной реакции без привязки к зрителю
type ReactionEventSummary struct {
	Emoji   string      `json:"emoji"`
	Count   int         `json:"count"`
	UserIDs []uuid.UUID `json:"user_ids"`
}

// MessageReactionUpdatedPayload - изменение реакций на сообщении
type MessageReactionUpdatedPayload struct {
	ConversationID uuid.UUID              `json:"conversation_id"`
	MessageID      uuid.UUID              `json:"message_id"`
	UserID         uuid.UUID              `json:"user_id"`
	Emoji          string                 `json:"emoji"`
	Added          bool                   `json:"added"`
	Reactions      []ReactionEventSummary `json:"reactions"`
	MemberIDs      []uuid.UUID            `json:"member_ids"`
}

// AccountDeletedPayload - удаление аккаунта в auth-service
type AccountDeletedPayload struct {
	UserID uuid.UUID `json:"user_id"`
}
