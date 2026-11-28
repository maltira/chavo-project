package models

import (
	"time"

	"github.com/google/uuid"
)

const (
	ConversationDirect = "direct"
	ConversationGroup  = "group"

	VisibilityPublic  = "public"
	VisibilityPrivate = "private"

	RoleMember = "member"
	RoleAdmin  = "admin"

	JoinPending  = "pending"
	JoinApproved = "approved"
	JoinRejected = "rejected"

	MessageUser   = "user"
	MessageSystem = "system"

	// события системных сообщений: sender - кто совершил, target - кого касается
	SystemJoined  = "joined"  // вступил сам или по одобренной заявке (sender == target)
	SystemAdded   = "added"   // админ добавил участника
	SystemLeft    = "left"    // вышел сам (sender == target)
	SystemRemoved = "removed" // админ исключил (в том числе с блокировкой)
	SystemPinned  = "pinned"  // закрепил сообщение для всех (ссылка - ReplyToMessageID, TargetID нет)
)

type Conversation struct {
	ID               uuid.UUID `json:"id"`
	ConversationType string    `json:"conversation_type"`
	Visibility       string    `json:"visibility"`
	Name             *string   `json:"name"`
	Description      *string   `json:"description"`
	AvatarURL        *string   `json:"avatar_url"`
	// Slug - код ссылки открытой группы; InviteCodeEnc - зашифрованный код закрытой
	Slug          *string      `json:"slug"`
	InviteCodeEnc []byte       `json:"-"`
	LastMessageAt time.Time    `json:"last_message_at"`
	CreatedAt     time.Time    `json:"created_at"`
	UpdatedAt     time.Time    `json:"updated_at"`
	Status        *Status       `json:"status,omitempty"`
	AvatarShape   *AvatarShape  `json:"avatar_shape,omitempty"`
	ProfileCover  *ProfileCover `json:"profile_cover,omitempty"`
}

type AvatarShape struct {
	Shape string
	Color string
}

type ProfileCover struct {
	Color   string
	Pattern string
}

type Status struct {
	Icon       string
	Text       string
	Background string
	Foreground string
	ExpiresAt  *time.Time
}

type Member struct {
	ConversationID    uuid.UUID  `json:"conversation_id"`
	UserID            uuid.UUID  `json:"user_id"`
	Role              string     `json:"role"`
	LastReadMessageID *uuid.UUID `json:"last_read_message_id"`
	JoinedAt          time.Time  `json:"joined_at"`
}

type Ban struct {
	UserID    uuid.UUID `json:"user_id"`
	BannedBy  uuid.UUID `json:"banned_by"`
	CreatedAt time.Time `json:"created_at"`
}

// Message — расшифрованное сообщение; Content == nil у удалённых.
type Message struct {
	ID               uuid.UUID  `json:"id"`
	ConversationID   uuid.UUID  `json:"conversation_id"`
	SenderID         uuid.UUID  `json:"sender_id"`
	Content          *string    `json:"content"`
	ReplyToMessageID *uuid.UUID `json:"reply_to_message_id"`
	IsEdited         bool       `json:"is_edited"`
	IsDeleted        bool       `json:"is_deleted"`
	Kind             string     `json:"kind"`
	SystemEvent      *string    `json:"system_event"`
	TargetID         *uuid.UUID `json:"target_id"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        *time.Time `json:"updated_at"`
	// IsForwarded - пересланная копия; ForwardedFromUserID - первый автор, nil - автор скрыл имя
	IsForwarded         bool       `json:"is_forwarded"`
	ForwardedFromUserID *uuid.UUID `json:"forwarded_from_user_id"`
	// Entities - форматирование текста; пусто - обычный текст
	Entities []Entity `json:"entities"`
	// IsSilent - отправлено без звука (не показывает уведомление и не воспроизводит звук)
	IsSilent bool `json:"is_silent"`
	// Reactions - агрегированные реакции на сообщение
	Reactions []ReactionSummary `json:"reactions"`
	// LinkPreview - превью ссылки (OpenGraph), если есть
	LinkPreview *LinkPreview `json:"link_preview,omitempty"`
	// Attachments - вложения сообщения (фото, альбомы, файлы)
	Attachments []Attachment `json:"attachments,omitempty"`
}

// Attachment - вложение, привязанное к сообщению (или ожидающее отправки)
type Attachment struct {
	ID         uuid.UUID `json:"id"`
	Kind       string    `json:"kind"`
	ObjectKey  string    `json:"object_key"`
	ThumbKey   *string   `json:"thumb_key,omitempty"`
	FileName   string    `json:"file_name"`
	MimeType   string    `json:"mime_type"`
	SizeBytes  int64     `json:"size_bytes"`
	Width      *int      `json:"width,omitempty"`
	Height     *int      `json:"height,omitempty"`
	BlurData   *string   `json:"blur_data,omitempty"`
	IsSpoiler  bool      `json:"is_spoiler,omitempty"`
	DurationMs *int      `json:"duration_ms,omitempty"`
	Waveform   []int     `json:"waveform,omitempty"`
}

// ConversationAttachment - элемент галереи/списка вложений чата с привязкой к сообщению
type ConversationAttachment struct {
	Attachment Attachment
	MessageID  uuid.UUID
	SenderID   uuid.UUID
	CreatedAt  time.Time
}

// LinkPreview - карточка OpenGraph-превью ссылки, привязанная к сообщению
type LinkPreview struct {
	URL         string  `json:"url"`
	Title       *string `json:"title,omitempty"`
	Description *string `json:"description,omitempty"`
	ImageURL    *string `json:"image_url,omitempty"`
	SiteName    *string `json:"site_name,omitempty"`
}

// ReactionSummary - агрегированная реакция на сообщение для конкретного зрителя
type ReactionSummary struct {
	Emoji   string      `json:"emoji"`
	Count   int         `json:"count"`
	Me      bool        `json:"me"`
	UserIDs []uuid.UUID `json:"user_ids"`
}

// MessagePage - страница истории сообщений в порядке от новых к старым
type MessagePage struct {
	Items    []Message
	HasOlder bool
	HasNewer bool
}

// виды форматирования текста
const (
	EntityBold          = "bold"
	EntityItalic        = "italic"
	EntityUnderline     = "underline"
	EntityStrikethrough = "strikethrough"
	EntityCode          = "code"
	EntityPre           = "pre"
	EntitySpoiler       = "spoiler"
	EntityBlockquote    = "blockquote"
	EntityTextLink      = "text_link"
	EntityURL           = "url"
	EntityMention       = "mention"
)

// Entity - форматированный фрагмент текста; Offset и Length в единицах UTF-16 (как индексы строки JS)
type Entity struct {
	Type     string  `json:"type"`
	Offset   int     `json:"offset"`
	Length   int     `json:"length"`
	URL      *string `json:"url,omitempty"`
	UserID   *string `json:"user_id,omitempty"`
	Language *string `json:"language,omitempty"`
}

// Закреп сообщения: для всех участников или только для себя (личный чат)
const (
	PinScopeAll = "all"
	PinScopeMe  = "me"
)

// PinnedMessage - закреплённое сообщение в том виде, в каком его видит участник
type PinnedMessage struct {
	Message  Message   `json:"message"`
	Scope    string    `json:"scope"`
	PinnedBy uuid.UUID `json:"pinned_by"`
	PinnedAt time.Time `json:"pinned_at"`
}

type JoinRequest struct {
	ID             uuid.UUID `json:"id"`
	ConversationID uuid.UUID `json:"conversation_id"`
	UserID         uuid.UUID `json:"user_id"`
	Status         string    `json:"status"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

type ConversationSummary struct {
	Conversation
	MyRole      string     `json:"my_role"`
	PeerID      *uuid.UUID `json:"peer_id"`
	LastMessage         *Message `json:"last_message"`
	UnreadCount         int      `json:"unread_count"`
	UnreadMentionsCount int      `json:"unread_mentions_count"`
	// LastMessageRead - последнее сообщение прочитал кто-то кроме его автора
	LastMessageRead bool `json:"last_message_read"`
	MembersCount    int  `json:"members_count"`
	// InviteCode - код ссылки закрытой группы, только для её админов и только в карточке чата
	InviteCode *string `json:"invite_code,omitempty"`
	// IsSaved - «Избранное»: личный чат с самим собой, PeerID у него нет
	IsSaved bool `json:"is_saved"`
	ChatSettings
}

// ChatSettings - личные настройки чата участника; видит и меняет только он сам
type ChatSettings struct {
	MutedUntil *time.Time `json:"muted_until"`
	ArchivedAt *time.Time `json:"archived_at"`
	PinnedAt   *time.Time `json:"pinned_at"`
}

// InviteInfo - краткая информация о группе по ссылке на чат
type InviteInfo struct {
	ConversationID uuid.UUID    `json:"conversation_id"`
	Visibility     string       `json:"visibility"`
	Slug           *string      `json:"slug"`
	Name           *string      `json:"name"`
	Description    *string      `json:"description"`
	AvatarURL      *string      `json:"avatar_url"`
	MembersCount   int          `json:"members_count"`
	IsMember       bool         `json:"is_member"`
	RequestStatus  *string      `json:"request_status"`
	Status         *Status       `json:"status,omitempty"`
	AvatarShape    *AvatarShape  `json:"avatar_shape,omitempty"`
	ProfileCover   *ProfileCover `json:"profile_cover,omitempty"`
}

// PublicGroup — краткая карточка публичной группы для поиска.
type PublicGroup struct {
	ID           uuid.UUID     `json:"id"`
	Name         string        `json:"name"`
	Description  *string       `json:"description"`
	AvatarURL    *string       `json:"avatar_url"`
	Slug         string        `json:"slug"`
	MembersCount int           `json:"members_count"`
	IsMember     bool          `json:"is_member"`
	Status       *Status       `json:"status,omitempty"`
	AvatarShape  *AvatarShape  `json:"avatar_shape,omitempty"`
	ProfileCover *ProfileCover `json:"profile_cover,omitempty"`
}
