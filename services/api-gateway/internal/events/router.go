// Package events — доставка событий из Kafka в WebSocket: разбор конверта, выбор получателей, отправка через Hub.
package events

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"go.uber.org/zap"

	"github.com/maltira/chavo-project-backend/services/api-gateway/internal/hub"
)

const (
	TopicAuthEvents         = "auth-events"
	TopicUserEvents         = "user-events"
	TopicConversationEvents = "conversation-events"
	TopicMessageEvents      = "message-events"

	TypeSessionRevoked = "session.revoked"
	TypeAccountDeleted = "user.account_deleted"

	TypeUserBlocked   = "user.blocked"
	TypeUserUnblocked = "user.unblocked"

	TypeConversationCreated = "conversation.created"
	TypeConversationUpdated = "conversation.updated"
	TypeConversationDeleted = "conversation.deleted"
	// TypeChatSettingsUpdated - личные настройки чата; member_ids - только сам участник (все его вкладки)
	TypeChatSettingsUpdated = "conversation.settings.updated"
	// TypePinsChanged - закрепы чата изменились; member_ids - все участники или владелец личного закрепа
	TypePinsChanged = "conversation.pins.changed"
	// TypeHistoryCleared - участник очистил историю чата только у себя
	TypeHistoryCleared      = "conversation.history.cleared"
	TypeMemberAdded         = "conversation.member.added"
	TypeMemberRemoved       = "conversation.member.removed"
	TypeJoinRequestCreated  = "conversation.join_request.created"
	TypeJoinRequestApproved = "conversation.join_request.approved"

	TypeMessageCreated         = "message.created"
	TypeMessageUpdated         = "message.updated"
	TypeMessageDeleted         = "message.deleted"
	TypeMessageRead            = "message.read"
	TypeMessageReactionUpdated = "message.reaction.updated"
)

// Topics — топики, которые читает Gateway.
var Topics = []string{TopicAuthEvents, TopicUserEvents, TopicConversationEvents, TopicMessageEvents}

// Поля маршрутизации и шифртекст клиенту не отправляются.
var hiddenFields = []string{"member_ids", "admin_ids", "author_ids", "session_ids", "content_enc", "entities_enc", "link_preview_enc"}

// ErrMalformed — событие нельзя разобрать; повтор его не исправит.
var ErrMalformed = errors.New("malformed event")

// Sink — часть Hub, нужная маршрутизации.
type Sink interface {
	SendToUsers(userIDs []string, msg []byte)
	SendToWatchers(userID string, msg []byte)
	CloseSID(sid string, final []byte, code int, reason string)
	CloseUser(userID string, final []byte, code int, reason string)
}

// Presence — новый direct-чат: собеседники начинают видеть присутствие друг друга.
type Presence interface {
	DirectCreated(ctx context.Context, a, b string)
}

// ProfileCache — сброс кеша профиля при удалении аккаунта.
type ProfileCache interface {
	Deleted(ctx context.Context, userID string) error
}

// MembershipCache - сброс кеша состава чата (для индикатора набора) при изменении участников
type MembershipCache interface {
	Invalidate(conversationID string)
}

// SessionRevoker — удаление отозванных сессий из Redis-whitelist при обработке событий безопасности.
type SessionRevoker interface {
	Revoke(ctx context.Context, sessionIDs ...string) error
}

// ImageProxySigner подменяет внешний URL картинки превью на подписанный прокси-путь Gateway
type ImageProxySigner interface {
	ProxyImageURL(rawURL string) string
}

// AttachmentURLSigner подписывает URL вложений сообщений перед отправкой в WS
type AttachmentURLSigner interface {
	AttachmentURL(id, variant string, download bool) string
}

type envelope struct {
	EventID    string          `json:"event_id"`
	EventType  string          `json:"event_type"`
	OccurredAt time.Time       `json:"occurred_at"`
	Payload    json.RawMessage `json:"payload"`
}

// recipients — поля payload, по которым выбираются получатели.
type recipients struct {
	ConversationID string   `json:"conversation_id"`
	MemberIDs      []string `json:"member_ids"`
	// ConversationType — у conversation.created ("direct" / "group").
	ConversationType string   `json:"conversation_type"`
	AdminIDs         []string `json:"admin_ids"`
	AuthorIDs        []string `json:"author_ids"`
	ReaderID         string   `json:"reader_id"`
	BlockerID        string   `json:"blocker_id"`
	BlockedID        string   `json:"blocked_id"`
	SessionID        string   `json:"session_id"`
	SessionIDs       []string `json:"session_ids"`
	UserID           string   `json:"user_id"`
}

// delivery — формат кадра для клиента.
type delivery struct {
	Type       string          `json:"type"`
	EventID    string          `json:"event_id"`
	OccurredAt time.Time       `json:"occurred_at"`
	Data       json.RawMessage `json:"data"`
}

type Options struct {
	// MaxAge — события старше доставляются клиентам не будут: после простоя клиенты синхронизируются через REST.
	MaxAge time.Duration
	// DedupTTL / DedupSize — сколько и как долго помнить обработанные event_id.
	DedupTTL  time.Duration
	DedupSize int
}

func DefaultOptions() Options {
	return Options{MaxAge: time.Minute, DedupTTL: time.Hour, DedupSize: 100_000}
}

type Router struct {
	sink       Sink
	presence   Presence
	profiles   ProfileCache
	sessions   SessionRevoker
	membership MembershipCache
	imgProxy   ImageProxySigner
	attSigner  AttachmentURLSigner
	log        *zap.Logger
	maxAge     time.Duration
	seen       *dedup
	now        func() time.Time
}

// presence может быть nil.
func NewRouter(sink Sink, presence Presence, profiles ProfileCache, opts Options, log *zap.Logger) *Router {
	return &Router{
		sink: sink, presence: presence, profiles: profiles, log: log, maxAge: opts.MaxAge,
		seen: newDedup(opts.DedupTTL, opts.DedupSize), now: time.Now,
	}
}

// SetMembershipCache подключает сброс кеша участников чата при смене состава.
func (r *Router) SetMembershipCache(c MembershipCache) {
	r.membership = c
}

// WithSessions подключает удаление ключей отозванных сессий из Redis при обработке auth-событий.
func (r *Router) WithSessions(sessions SessionRevoker) *Router {
	r.sessions = sessions
	return r
}

// WithImageProxy подключает подпись и проксирование og:image в WS-событиях сообщений.
func (r *Router) WithImageProxy(signer ImageProxySigner) *Router {
	r.imgProxy = signer
	return r
}

// WithAttachmentSigner подключает подпись URL вложений в WS-событиях сообщений.
func (r *Router) WithAttachmentSigner(signer AttachmentURLSigner) *Router {
	r.attSigner = signer
	return r
}

// Handle обрабатывает одно событие. Ошибка, кроме ErrMalformed, означает временный сбой: событие стоит повторить.
// Неизвестные типы пропускаются без ошибки.
func (r *Router) Handle(ctx context.Context, value []byte) error {
	var ev envelope
	if err := json.Unmarshal(value, &ev); err != nil || ev.EventID == "" || ev.EventType == "" || len(ev.Payload) == 0 {
		return ErrMalformed
	}
	now := r.now()
	if r.seen.has(ev.EventID, now) {
		return nil
	}
	var to recipients
	if err := json.Unmarshal(ev.Payload, &to); err != nil {
		return ErrMalformed
	}

	if err := r.route(ctx, ev, to, now); err != nil {
		return err
	}
	r.seen.add(ev.EventID, now)
	return nil
}

func (r *Router) route(ctx context.Context, ev envelope, to recipients, now time.Time) error {
	log := r.log.With(zap.String("event_id", ev.EventID), zap.String("event_type", ev.EventType))

	// События безопасности обрабатываются независимо от возраста: отозванная сессия не должна оставаться на связи.
	switch ev.EventType {
	case TypeSessionRevoked:
		if to.SessionID == "" {
			return ErrMalformed
		}
		if r.sessions != nil {
			if err := r.sessions.Revoke(ctx, to.SessionID); err != nil {
				return err
			}
		}
		final, err := r.frame(ev)
		if err != nil {
			return err
		}
		r.sink.CloseSID(to.SessionID, final, hub.CloseSessionRevoked, "session revoked")
		log.Debug("ws session closed", zap.String("sid", to.SessionID))
		return nil
	case TypeAccountDeleted:
		if to.UserID == "" {
			return ErrMalformed
		}
		if r.sessions != nil && len(to.SessionIDs) > 0 {
			if err := r.sessions.Revoke(ctx, to.SessionIDs...); err != nil {
				return err
			}
		}
		if err := r.profiles.Deleted(ctx, to.UserID); err != nil {
			return err
		}
		final, err := r.frame(ev)
		if err != nil {
			return err
		}
		r.sink.CloseUser(to.UserID, final, hub.CloseSessionRevoked, "account deleted")
		// уведомляем собеседников и подписчиков, чтобы открытый личный чат сразу обновил профиль и заблокировал ввод
		r.sink.SendToWatchers(to.UserID, final)
		log.Debug("ws user closed", zap.String("user_id", to.UserID))
		return nil
	}

	// Наблюдение не зависит от возраста события: оно нужно, пока живы соединения.
	if ev.EventType == TypeConversationCreated && to.ConversationType == "direct" && len(to.MemberIDs) == 2 && r.presence != nil {
		r.presence.DirectCreated(ctx, to.MemberIDs[0], to.MemberIDs[1])
	}
	if r.membership != nil && to.ConversationID != "" {
		switch ev.EventType {
		case TypeMemberAdded, TypeMemberRemoved, TypeConversationDeleted:
			r.membership.Invalidate(to.ConversationID)
		}
	}

	var users []string
	switch ev.EventType {
	case TypeMessageCreated, TypeMessageUpdated, TypeMessageDeleted, TypeMessageReactionUpdated,
		TypeConversationCreated, TypeConversationUpdated, TypeConversationDeleted,
		TypeMemberAdded, TypeMemberRemoved, TypeJoinRequestApproved, TypeChatSettingsUpdated,
		TypePinsChanged, TypeHistoryCleared:
		users = to.MemberIDs
	case TypeMessageRead:
		// Читатель получает событие во все свои вкладки: счётчик непрочитанных синхронизируется между ними.
		users = append(append([]string{}, to.AuthorIDs...), to.ReaderID)
	case TypeJoinRequestCreated:
		users = to.AdminIDs
	case TypeUserBlocked, TypeUserUnblocked:
		users = []string{to.BlockerID, to.BlockedID}
	default:
		log.Debug("event type not delivered")
		return nil
	}

	if ev.OccurredAt.IsZero() {
		return ErrMalformed
	}
	if age := now.Sub(ev.OccurredAt); age > r.maxAge {
		log.Debug("stale event skipped", zap.Duration("age", age))
		return nil
	}
	users = unique(users)
	if len(users) == 0 {
		return nil
	}
	msg, err := r.frame(ev)
	if err != nil {
		return err
	}
	r.sink.SendToUsers(users, msg)
	log.Debug("event delivered", zap.Int("recipients", len(users)))
	return nil
}

// frame собирает кадр для клиента, вырезая поля маршрутизации из payload и проксируя image_url превью.
func (r *Router) frame(ev envelope) ([]byte, error) {
	var data map[string]json.RawMessage
	if err := json.Unmarshal(ev.Payload, &data); err != nil {
		return nil, ErrMalformed
	}
	for _, f := range hiddenFields {
		delete(data, f)
	}
	if ev.EventType == TypeMessageCreated || ev.EventType == TypeMessageUpdated {
		if rawLP, ok := data["link_preview"]; ok && len(rawLP) > 0 && string(rawLP) != "null" {
			var lp map[string]any
			if err := json.Unmarshal(rawLP, &lp); err == nil && lp != nil {
				if rawImg, hasImg := lp["image_url"].(string); hasImg && rawImg != "" {
					proxied := ""
					if r.imgProxy != nil {
						proxied = r.imgProxy.ProxyImageURL(rawImg)
					}
					if proxied != "" {
						lp["image_url"] = proxied
					} else {
						delete(lp, "image_url")
					}
					if rewritten, err := json.Marshal(lp); err == nil {
						data["link_preview"] = rewritten
					}
				}
			}
		}
		if rawAtts, ok := data["attachments"]; ok && len(rawAtts) > 0 && string(rawAtts) != "null" {
			var atts []map[string]any
			if err := json.Unmarshal(rawAtts, &atts); err == nil {
				for _, att := range atts {
					id, _ := att["id"].(string)
					thumbKey, _ := att["thumb_key"].(string)
					delete(att, "object_key")
					delete(att, "thumb_key")
					if id != "" {
						if r.attSigner != nil {
							att["url"] = r.attSigner.AttachmentURL(id, "", false)
							att["download_url"] = r.attSigner.AttachmentURL(id, "", true)
							if thumbKey != "" {
								att["thumb_url"] = r.attSigner.AttachmentURL(id, "thumb", false)
							}
						} else {
							att["url"] = "/api/media/attachments/" + id
							att["download_url"] = "/api/media/attachments/" + id + "?download=1"
							if thumbKey != "" {
								att["thumb_url"] = "/api/media/attachments/" + id + "?variant=thumb"
							}
						}
					}
				}
				if rewritten, err := json.Marshal(atts); err == nil {
					data["attachments"] = rewritten
				}
			}
		}
	}
	payload, err := json.Marshal(data)
	if err != nil {
		return nil, ErrMalformed
	}
	msg, err := json.Marshal(delivery{Type: ev.EventType, EventID: ev.EventID, OccurredAt: ev.OccurredAt, Data: payload})
	if err != nil {
		return nil, ErrMalformed
	}
	return msg, nil
}

func unique(ids []string) []string {
	seen := make(map[string]struct{}, len(ids))
	res := ids[:0:0]
	for _, id := range ids {
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		res = append(res, id)
	}
	return res
}
