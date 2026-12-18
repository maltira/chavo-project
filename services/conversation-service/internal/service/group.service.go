package service

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/maltira/chavo-project-backend/proto/avatarshape"
	"github.com/maltira/chavo-project-backend/proto/media"
	"github.com/maltira/chavo-project-backend/proto/profilecover"
	"github.com/maltira/chavo-project-backend/proto/status"
	"github.com/maltira/chavo-project-backend/services/conversation-service/internal/apperror"
	"github.com/maltira/chavo-project-backend/services/conversation-service/internal/client/userclient"
	"github.com/maltira/chavo-project-backend/services/conversation-service/internal/events"
	"github.com/maltira/chavo-project-backend/services/conversation-service/internal/models"
	"github.com/maltira/chavo-project-backend/services/conversation-service/internal/repository"
	"github.com/maltira/chavo-project-backend/services/conversation-service/pkg/crypto"
)

const (
	maxGroupNameLength   = 100
	maxDescriptionLength = 255
	maxUsersPerRequest   = 100
	maxGroupMembers      = 5000
)

type CreateGroupInput struct {
	Name        string
	Description *string
	AvatarURL   *string
	Visibility  string
	// Slug - код ссылки, обязателен для открытой группы; у закрытой код генерируется
	Slug      *string
	MemberIDs []uuid.UUID
}

// UpdateGroupInput: nil — поле не меняется; для description и avatar_url пустая строка очищает значение.
type UpdateGroupInput struct {
	Name        *string
	Description *string
	AvatarURL   *string
	Visibility  *string
	// Slug меняет код ссылки открытой группы; обязателен при переходе в открытую
	Slug *string
}

// GroupResult содержит код ссылки закрытой группы в момент его выпуска; потом его видят админы в карточке чата
type GroupResult struct {
	Conversation models.Conversation
	InviteToken  *string
}

type GroupService interface {
	Moderate(ctx context.Context, actorID, convID uuid.UUID, in ModerateGroupInput) ([]string, error)
	AdminDelete(ctx context.Context, actorID, convID uuid.UUID) error
	Create(ctx context.Context, creatorID uuid.UUID, in CreateGroupInput) (*GroupResult, error)
	Update(ctx context.Context, userID, convID uuid.UUID, in UpdateGroupInput) (*GroupResult, error)
	// Delete: группа - выход участника или удаление админом; личный чат - у себя (история скрыта, чат вернётся
	// со следующим сообщением) или forEveryone - целиком у обоих
	Delete(ctx context.Context, userID, convID uuid.UUID, forEveryone bool) error
	Join(ctx context.Context, userID, convID uuid.UUID) error
	ListMembers(ctx context.Context, userID, convID uuid.UUID, limit, offset int) ([]models.Member, error)
	AddMembers(ctx context.Context, adminID, convID uuid.UUID, userIDs []uuid.UUID) error
	SetRole(ctx context.Context, adminID, convID, targetID uuid.UUID, role string) error
	// RemoveMember: kick или выход; ban=true (только admin, не себя) ещё и закрывает возвращение в группу.
	RemoveMember(ctx context.Context, actorID, convID, targetID uuid.UUID, ban bool) error
	ListBans(ctx context.Context, adminID, convID uuid.UUID, limit, offset int) ([]models.Ban, error)
	Unban(ctx context.Context, adminID, convID, targetID uuid.UUID) error
	// SetStatus ставит новый статус группы целиком (прежний заменяется); только admin, direct - ErrForbidden
	// событий нет: участники увидят статус при следующей загрузке группы
	SetStatus(ctx context.Context, adminID, convID uuid.UUID, in status.Input) (*models.Status, error)
	ClearStatus(ctx context.Context, adminID, convID uuid.UUID) error
	// SetAvatarShape ставит новую фигуру за аватаром группы целиком; только admin, direct - ErrForbidden
	SetAvatarShape(ctx context.Context, adminID, convID uuid.UUID, shape, color string) (*models.AvatarShape, error)
	ClearAvatarShape(ctx context.Context, adminID, convID uuid.UUID) error
	// SetProfileCover ставит обложку группы целиком; только admin, direct - ErrForbidden
	SetProfileCover(ctx context.Context, adminID, convID uuid.UUID, color, pattern string) (*models.ProfileCover, error)
	ClearProfileCover(ctx context.Context, adminID, convID uuid.UUID) error

	// История аватарок: до media.MaxAvatarHistory последних фото, текущее - самое новое. Менять - только admin,
	// участники узнают по conversation.updated (fields: avatar_url). Файлы хранит и удаляет Gateway: сервис лишь
	// возвращает адреса выпавших и удалённых фото
	// ListAvatars видят участники и все - у открытой группы
	ListAvatars(ctx context.Context, userID, convID uuid.UUID) ([]repository.AvatarPhoto, error)
	AddAvatar(ctx context.Context, adminID, convID uuid.UUID, url string) ([]string, error)
	SelectAvatar(ctx context.Context, adminID, convID, photoID uuid.UUID) error
	// DeleteAvatar убирает фото (nil - текущее) и возвращает его адрес
	DeleteAvatar(ctx context.Context, adminID, convID uuid.UUID, photoID *uuid.UUID) (string, error)
	// HandleAccountDeleted выводит удалённого пользователя из всех групп (передавая права админа или удаляя пустую группу)
	HandleAccountDeleted(ctx context.Context, userID uuid.UUID) error
}

type groupService struct {
	db      *repository.DB
	convs   repository.ConversationRepository
	outbox  repository.OutboxRepository
	users   userclient.Client
	bans    repository.BanRepository
	avatars repository.AvatarHistoryRepository
	cipher  *crypto.Cipher
	system  systemPoster
	now     func() time.Time
}

func NewGroupService(
	db *repository.DB,
	convs repository.ConversationRepository,
	outbox repository.OutboxRepository,
	users userclient.Client,
	bans repository.BanRepository,
	avatars repository.AvatarHistoryRepository,
	cipher *crypto.Cipher,
	msgs repository.MessageRepository,
) GroupService {
	return &groupService{
		db: db, convs: convs, outbox: outbox, users: users, bans: bans, avatars: avatars, cipher: cipher,
		system: systemPoster{msgs: msgs, convs: convs, outbox: outbox}, now: time.Now,
	}
}

func (s *groupService) publish(ctx context.Context, q repository.DBTX, topic string, convID uuid.UUID, eventType string, payload any) error {
	return s.outbox.Insert(ctx, q, topic, convID.String(), events.NewEvent(eventType, payload))
}

func validVisibility(v string) bool {
	return v == models.VisibilityPublic || v == models.VisibilityPrivate
}

// optionalText обрезает пробелы и превращает пустую строку в nil.
func optionalText(v *string, maxLen int) (*string, error) {
	if v == nil {
		return nil, nil
	}
	t := strings.TrimSpace(*v)
	if utf8.RuneCountInString(t) > maxLen {
		return nil, apperror.ErrIncorrectData
	}
	if t == "" {
		return nil, nil
	}
	return &t, nil
}

// optionalAvatarURL: пустая строка убирает аватарку (nil), иначе принимается только путь,
// который выдал Gateway после загрузки - чужую картинку (например, трекер) поставить нельзя
func optionalAvatarURL(v *string) (*string, error) {
	if v == nil {
		return nil, nil
	}
	return media.NormalizeAvatarURL(strings.TrimSpace(*v))
}

// ensureCapacity требует, чтобы строка conversation была заблокирована в этой транзакции:
// иначе параллельные вступления могут вместе превысить лимит.
func ensureCapacity(ctx context.Context, convs repository.ConversationRepository, q repository.DBTX, convID uuid.UUID, adding int) error {
	n, err := convs.CountMembers(ctx, q, convID)
	if err != nil {
		return err
	}
	if n+adding > maxGroupMembers {
		return apperror.ErrGroupFull
	}
	return nil
}

func validateGroupName(name string) (string, error) {
	n := strings.TrimSpace(name)
	if c := utf8.RuneCountInString(n); c < 1 || c > maxGroupNameLength {
		return "", apperror.ErrIncorrectData
	}
	return n, nil
}

// uniqueOthers убирает дубликаты и самого актора, сохраняя порядок.
func uniqueOthers(ids []uuid.UUID, self uuid.UUID) []uuid.UUID {
	seen := map[uuid.UUID]bool{self: true}
	res := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			res = append(res, id)
		}
	}
	return res
}

// ensureInvitable проверяет в user-service, что пользователи существуют и их можно пригласить в группу:
// приглашения не запрещены и нет блокировки между ними и приглашающим.
func (s *groupService) ensureInvitable(ctx context.Context, inviterID uuid.UUID, ids []uuid.UUID) error {
	for _, id := range ids {
		exists, err := s.users.UserExists(ctx, id)
		if err != nil {
			return err
		}
		if !exists {
			return apperror.ErrUserNotFound
		}
		allowed, err := s.users.GroupInviteAllowed(ctx, id, inviterID)
		if err != nil {
			return err
		}
		if !allowed {
			return apperror.ErrInviteNotAllowed
		}
	}
	return nil
}

// requireGroupAdmin: участник, группа (не direct), роль admin.
func (s *groupService) requireGroupAdmin(ctx context.Context, q repository.DBTX, convID, userID uuid.UUID) error {
	return ensureGroupAdmin(ctx, s.convs, q, convID, userID)
}

func ensureGroupAdmin(ctx context.Context, convs repository.ConversationRepository, q repository.DBTX, convID, userID uuid.UUID) error {
	access, err := convs.Access(ctx, q, convID, userID)
	if err != nil {
		return err
	}
	if access.Type != models.ConversationGroup || access.Role != models.RoleAdmin {
		return apperror.ErrForbidden
	}
	return nil
}

func (s *groupService) Create(ctx context.Context, creatorID uuid.UUID, in CreateGroupInput) (*GroupResult, error) {
	name, err := validateGroupName(in.Name)
	if err != nil {
		return nil, err
	}
	description, err := optionalText(in.Description, maxDescriptionLength)
	if err != nil {
		return nil, err
	}
	avatar, err := optionalAvatarURL(in.AvatarURL)
	if err != nil {
		return nil, err
	}
	visibility := in.Visibility
	if visibility == "" {
		visibility = models.VisibilityPrivate
	}
	if !validVisibility(visibility) {
		return nil, apperror.ErrIncorrectData
	}
	members := uniqueOthers(in.MemberIDs, creatorID)
	if len(members) > maxUsersPerRequest {
		return nil, apperror.ErrIncorrectData
	}
	if 1+len(members) > maxGroupMembers {
		return nil, apperror.ErrGroupFull
	}
	if visibility == models.VisibilityPublic && (in.Slug == nil || strings.TrimSpace(*in.Slug) == "") {
		return nil, apperror.ErrSlugRequired
	}
	if visibility == models.VisibilityPublic && !slugPattern.MatchString(strings.TrimSpace(*in.Slug)) {
		return nil, apperror.ErrSlugInvalid
	}
	if err = s.ensureInvitable(ctx, creatorID, members); err != nil {
		return nil, err
	}

	res := &GroupResult{}
	err = s.db.WithTx(ctx, func(tx repository.DBTX) error {
		g := repository.NewGroup{Name: name, Description: description, AvatarURL: avatar, Visibility: visibility}
		if visibility == models.VisibilityPublic {
			slug, err := validateSlug(ctx, s.convs, tx, *in.Slug)
			if err != nil {
				return err
			}
			g.Slug = &slug
		} else {
			code, err := issueInviteCode(ctx, s.convs, tx, s.cipher)
			if err != nil {
				return err
			}
			g.InviteTokenHash, g.InviteTokenEnc = &code.hash, code.enc
			res.InviteToken = &code.code
		}
		convID, err := s.convs.CreateGroup(ctx, tx, g)
		if err != nil {
			return err
		}
		if err = s.convs.AddMember(ctx, tx, convID, creatorID, models.RoleAdmin); err != nil {
			return err
		}
		for _, id := range members {
			if err = s.convs.AddMember(ctx, tx, convID, id, models.RoleMember); err != nil {
				return err
			}
		}

		conv, err := s.convs.Lock(ctx, tx, convID)
		if err != nil {
			return err
		}
		res.Conversation = *conv

		memberIDs, err := s.convs.MemberIDs(ctx, tx, convID)
		if err != nil {
			return err
		}
		return s.publish(ctx, tx, events.TopicConversationEvents, convID, events.TypeConversationCreated, events.ConversationCreatedPayload{
			ConversationID: convID, ConversationType: models.ConversationGroup, CreatedBy: creatorID, MemberIDs: memberIDs,
		})
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

func (s *groupService) Update(ctx context.Context, userID, convID uuid.UUID, in UpdateGroupInput) (*GroupResult, error) {
	updates := map[string]any{}
	var fields []string

	if in.Name != nil {
		name, err := validateGroupName(*in.Name)
		if err != nil {
			return nil, err
		}
		updates["name"] = name
		fields = append(fields, "name")
	}
	if in.Description != nil {
		d, err := optionalText(in.Description, maxDescriptionLength)
		if err != nil {
			return nil, err
		}
		updates["description"] = d
		fields = append(fields, "description")
	}
	if in.AvatarURL != nil {
		a, err := optionalAvatarURL(in.AvatarURL)
		if err != nil {
			return nil, err
		}
		updates["avatar_url"] = a
		fields = append(fields, "avatar_url")
	}
	if in.Visibility != nil && !validVisibility(*in.Visibility) {
		return nil, apperror.ErrIncorrectData
	}
	if in.Slug != nil && !slugPattern.MatchString(strings.TrimSpace(*in.Slug)) {
		return nil, apperror.ErrSlugInvalid
	}
	if len(updates) == 0 && in.Visibility == nil && in.Slug == nil {
		return nil, apperror.ErrIncorrectData
	}

	res := &GroupResult{}
	err := s.db.WithTx(ctx, func(tx repository.DBTX) error {
		conv, err := s.convs.Lock(ctx, tx, convID)
		if err != nil {
			return err
		}
		if err = s.requireGroupAdmin(ctx, tx, convID, userID); err != nil {
			return err
		}

		changes := map[string]any{}
		for k, v := range updates {
			changes[k] = v
		}
		changedFields := append([]string(nil), fields...)

		visibility := conv.Visibility
		if in.Visibility != nil {
			visibility = *in.Visibility
		}
		if visibility != conv.Visibility {
			changes["visibility"] = visibility
			changedFields = append(changedFields, "visibility")
		}
		switch {
		case visibility == models.VisibilityPrivate && conv.Visibility == models.VisibilityPublic:
			// старая ссылка открытой группы перестаёт работать, у закрытой - новый сгенерированный код
			code, err := issueInviteCode(ctx, s.convs, tx, s.cipher)
			if err != nil {
				return err
			}
			changes["public_slug"] = nil
			changes["invite_token_hash"], changes["invite_token_enc"] = code.hash, code.enc
			changedFields = append(changedFields, "slug")
			res.InviteToken = &code.code
		case visibility == models.VisibilityPublic:
			// код закрытой группы стирается, у открытой ссылку задаёт админ
			if in.Slug == nil && conv.Visibility == models.VisibilityPrivate {
				return apperror.ErrSlugRequired
			}
			if in.Slug != nil && (conv.Slug == nil || strings.TrimSpace(*in.Slug) != *conv.Slug) {
				slug, err := validateSlug(ctx, s.convs, tx, *in.Slug)
				if err != nil {
					return err
				}
				changes["public_slug"] = slug
				changedFields = append(changedFields, "slug")
			}
			if conv.Visibility == models.VisibilityPrivate {
				changes["invite_token_hash"], changes["invite_token_enc"] = nil, nil
			}
		}

		if len(changes) > 0 {
			if err = s.convs.UpdateGroup(ctx, tx, convID, changes); err != nil {
				return err
			}
			memberIDs, err := s.convs.MemberIDs(ctx, tx, convID)
			if err != nil {
				return err
			}
			if err = s.publish(ctx, tx, events.TopicConversationEvents, convID, events.TypeConversationUpdated, events.ConversationUpdatedPayload{
				ConversationID: convID, UpdatedBy: userID, Fields: changedFields, MemberIDs: memberIDs,
			}); err != nil {
				return err
			}
		}

		updated, err := s.convs.Lock(ctx, tx, convID)
		if err != nil {
			return err
		}
		res.Conversation = *updated
		return nil
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

func (s *groupService) Delete(ctx context.Context, userID, convID uuid.UUID, forEveryone bool) error {
	return s.db.WithTx(ctx, func(tx repository.DBTX) error {
		if _, err := s.convs.Lock(ctx, tx, convID); err != nil {
			return err
		}
		access, err := s.convs.Access(ctx, tx, convID, userID)
		if err != nil {
			return err
		}
		if access.Type == models.ConversationDirect && !forEveryone {
			if err = s.convs.HideAndClearDirect(ctx, tx, convID, userID); err != nil {
				return err
			}
			return s.publish(ctx, tx, events.TopicConversationEvents, convID, events.TypeConversationDeleted, events.ConversationDeletedPayload{
				ConversationID: convID, ConversationType: access.Type, DeletedBy: userID, MemberIDs: []uuid.UUID{userID},
			})
		}
		if access.Type == models.ConversationGroup && access.Role == models.RoleMember {
			return s.removeLocked(ctx, tx, convID, userID, userID, false)
		}

		// группа (admin) или личный чат для обоих: строка удаляется с историей, следующее сообщение создаст новый direct
		memberIDs, err := s.convs.MemberIDs(ctx, tx, convID)
		if err != nil {
			return err
		}
		if err = s.convs.Delete(ctx, tx, convID); err != nil {
			return err
		}
		return s.publish(ctx, tx, events.TopicConversationEvents, convID, events.TypeConversationDeleted, events.ConversationDeletedPayload{
			ConversationID: convID, ConversationType: access.Type, DeletedBy: userID, ForEveryone: true, MemberIDs: memberIDs,
		})
	})
}

func (s *groupService) Join(ctx context.Context, userID, convID uuid.UUID) error {
	return s.db.WithTx(ctx, func(tx repository.DBTX) error {
		conv, err := s.convs.Lock(ctx, tx, convID)
		if err != nil {
			return err
		}
		if conv.ConversationType != models.ConversationGroup || conv.Visibility != models.VisibilityPublic {
			return apperror.ErrForbidden
		}
		if _, err = s.convs.MemberRole(ctx, tx, convID, userID); err == nil {
			return apperror.ErrAlreadyMember
		} else if !errors.Is(err, apperror.ErrNotFound) {
			return err
		}
		if banned, err := s.bans.IsBanned(ctx, tx, convID, userID); err != nil {
			return err
		} else if banned {
			return apperror.ErrBanned
		}
		if err = ensureCapacity(ctx, s.convs, tx, convID, 1); err != nil {
			return err
		}
		if err = s.convs.AddMember(ctx, tx, convID, userID, models.RoleMember); err != nil {
			return err
		}
		if err = s.system.post(ctx, tx, convID, userID, userID, models.SystemJoined); err != nil {
			return err
		}
		memberIDs, err := s.convs.MemberIDs(ctx, tx, convID)
		if err != nil {
			return err
		}
		return s.publish(ctx, tx, events.TopicConversationEvents, convID, events.TypeMemberAdded, events.MemberAddedPayload{
			ConversationID: convID, UserIDs: []uuid.UUID{userID}, AddedBy: userID, MemberIDs: memberIDs,
		})
	})
}

func (s *groupService) ListMembers(ctx context.Context, userID, convID uuid.UUID, limit, offset int) ([]models.Member, error) {
	if _, err := s.convs.Access(ctx, s.db.Q(), convID, userID); err != nil {
		return nil, err
	}
	return s.convs.ListMembers(ctx, s.db.Q(), convID, limit, offset)
}

func (s *groupService) AddMembers(ctx context.Context, adminID, convID uuid.UUID, userIDs []uuid.UUID) error {
	ids := uniqueOthers(userIDs, adminID)
	if len(ids) == 0 || len(ids) > maxUsersPerRequest {
		return apperror.ErrIncorrectData
	}
	// Ранний отказ до сетевых вызовов; окончательная проверка прав — в транзакции.
	if err := s.requireGroupAdmin(ctx, s.db.Q(), convID, adminID); err != nil {
		return err
	}
	if err := s.ensureInvitable(ctx, adminID, ids); err != nil {
		return err
	}

	return s.db.WithTx(ctx, func(tx repository.DBTX) error {
		if _, err := s.convs.Lock(ctx, tx, convID); err != nil {
			return err
		}
		if err := s.requireGroupAdmin(ctx, tx, convID, adminID); err != nil {
			return err
		}
		if err := ensureCapacity(ctx, s.convs, tx, convID, len(ids)); err != nil {
			return err
		}
		for _, id := range ids {
			if _, err := s.convs.MemberRole(ctx, tx, convID, id); err == nil {
				return apperror.ErrAlreadyMember
			} else if !errors.Is(err, apperror.ErrNotFound) {
				return err
			}
			if banned, err := s.bans.IsBanned(ctx, tx, convID, id); err != nil {
				return err
			} else if banned {
				return apperror.ErrBanned
			}
			if err := s.convs.AddMember(ctx, tx, convID, id, models.RoleMember); err != nil {
				return err
			}
			if err := s.system.post(ctx, tx, convID, adminID, id, models.SystemAdded); err != nil {
				return err
			}
		}
		memberIDs, err := s.convs.MemberIDs(ctx, tx, convID)
		if err != nil {
			return err
		}
		return s.publish(ctx, tx, events.TopicConversationEvents, convID, events.TypeMemberAdded, events.MemberAddedPayload{
			ConversationID: convID, UserIDs: ids, AddedBy: adminID, MemberIDs: memberIDs,
		})
	})
}

func (s *groupService) SetRole(ctx context.Context, adminID, convID, targetID uuid.UUID, role string) error {
	if role != models.RoleAdmin && role != models.RoleMember {
		return apperror.ErrIncorrectData
	}
	return s.db.WithTx(ctx, func(tx repository.DBTX) error {
		if _, err := s.convs.Lock(ctx, tx, convID); err != nil {
			return err
		}
		if err := s.requireGroupAdmin(ctx, tx, convID, adminID); err != nil {
			return err
		}
		current, err := s.convs.MemberRole(ctx, tx, convID, targetID)
		if err != nil {
			return err
		}
		if current == role {
			return nil
		}
		if current == models.RoleAdmin {
			admins, err := s.convs.CountAdmins(ctx, tx, convID)
			if err != nil {
				return err
			}
			if admins <= 1 {
				return apperror.ErrLastAdmin
			}
		}
		if _, err = s.convs.SetMemberRole(ctx, tx, convID, targetID, role); err != nil {
			return err
		}
		memberIDs, err := s.convs.MemberIDs(ctx, tx, convID)
		if err != nil {
			return err
		}
		return s.publish(ctx, tx, events.TopicConversationEvents, convID, events.TypeConversationUpdated, events.ConversationUpdatedPayload{
			ConversationID: convID, UpdatedBy: adminID, Fields: []string{"member_role"}, TargetUserID: &targetID, MemberIDs: memberIDs,
		})
	})
}

// RemoveMember: kick (admin) или выход (target == actor); ban возможен только при kick.
func (s *groupService) RemoveMember(ctx context.Context, actorID, convID, targetID uuid.UUID, ban bool) error {
	if ban && actorID == targetID {
		return apperror.ErrIncorrectData
	}
	return s.db.WithTx(ctx, func(tx repository.DBTX) error {
		if _, err := s.convs.Lock(ctx, tx, convID); err != nil {
			return err
		}
		return s.removeLocked(ctx, tx, convID, actorID, targetID, ban)
	})
}

func (s *groupService) ListBans(ctx context.Context, adminID, convID uuid.UUID, limit, offset int) ([]models.Ban, error) {
	q := s.db.Q()
	if err := s.requireGroupAdmin(ctx, q, convID, adminID); err != nil {
		return nil, err
	}
	return s.bans.List(ctx, q, convID, limit, offset)
}

func (s *groupService) Unban(ctx context.Context, adminID, convID, targetID uuid.UUID) error {
	return s.db.WithTx(ctx, func(tx repository.DBTX) error {
		if _, err := s.convs.Lock(ctx, tx, convID); err != nil {
			return err
		}
		if err := s.requireGroupAdmin(ctx, tx, convID, adminID); err != nil {
			return err
		}
		removed, err := s.bans.Unban(ctx, tx, convID, targetID)
		if err != nil {
			return err
		}
		if !removed {
			return apperror.ErrNotFound
		}
		return nil
	})
}

// removeLocked требует, чтобы строка conversation уже была заблокирована в этой транзакции.
func (s *groupService) removeLocked(ctx context.Context, tx repository.DBTX, convID, actorID, targetID uuid.UUID, ban bool) error {
	access, err := s.convs.Access(ctx, tx, convID, actorID)
	if err != nil {
		return err
	}
	if access.Type != models.ConversationGroup {
		return apperror.ErrForbidden
	}
	if actorID != targetID && access.Role != models.RoleAdmin {
		return apperror.ErrForbidden
	}

	targetRole, err := s.convs.MemberRole(ctx, tx, convID, targetID)
	if err != nil {
		return err
	}
	if targetRole == models.RoleAdmin {
		admins, err := s.convs.CountAdmins(ctx, tx, convID)
		if err != nil {
			return err
		}
		if admins <= 1 {
			return apperror.ErrLastAdmin
		}
	}
	if _, err = s.convs.RemoveMember(ctx, tx, convID, targetID); err != nil {
		return err
	}
	if ban {
		if err = s.bans.Ban(ctx, tx, convID, targetID, actorID); err != nil {
			return err
		}
	}
	// бан в истории пишется как обычное исключение: блокировку видят только админы
	event := models.SystemRemoved
	if actorID == targetID {
		event = models.SystemLeft
	}
	if err = s.system.post(ctx, tx, convID, actorID, targetID, event); err != nil {
		return err
	}

	remaining, err := s.convs.MemberIDs(ctx, tx, convID)
	if err != nil {
		return err
	}
	return s.publish(ctx, tx, events.TopicConversationEvents, convID, events.TypeMemberRemoved, events.MemberRemovedPayload{
		ConversationID: convID, UserID: targetID, RemovedBy: actorID, Banned: ban, MemberIDs: append(remaining, targetID),
	})
}

func (s *groupService) SetStatus(ctx context.Context, adminID, convID uuid.UUID, in status.Input) (*models.Status, error) {
	v, err := status.Validate(in, s.now())
	if err != nil {
		return nil, err
	}
	st := models.Status{Icon: v.Icon, Text: v.Text, Background: v.Background, Foreground: v.Foreground, ExpiresAt: v.ExpiresAt}
	err = s.db.WithTx(ctx, func(tx repository.DBTX) error {
		if _, err := s.convs.Lock(ctx, tx, convID); err != nil {
			return err
		}
		if err := s.requireGroupAdmin(ctx, tx, convID, adminID); err != nil {
			return err
		}
		return s.convs.SetStatus(ctx, tx, convID, adminID, st)
	})
	if err != nil {
		return nil, err
	}
	return &st, nil
}

func (s *groupService) ClearStatus(ctx context.Context, adminID, convID uuid.UUID) error {
	return s.db.WithTx(ctx, func(tx repository.DBTX) error {
		if _, err := s.convs.Lock(ctx, tx, convID); err != nil {
			return err
		}
		if err := s.requireGroupAdmin(ctx, tx, convID, adminID); err != nil {
			return err
		}
		_, err := s.convs.ClearStatus(ctx, tx, convID)
		return err
	})
}

func (s *groupService) SetAvatarShape(ctx context.Context, adminID, convID uuid.UUID, shape, color string) (*models.AvatarShape, error) {
	v, err := avatarshape.Validate(shape, color)
	if err != nil {
		return nil, err
	}
	sh := models.AvatarShape{Shape: v.Shape, Color: v.Color}
	err = s.db.WithTx(ctx, func(tx repository.DBTX) error {
		if _, err := s.convs.Lock(ctx, tx, convID); err != nil {
			return err
		}
		if err := s.requireGroupAdmin(ctx, tx, convID, adminID); err != nil {
			return err
		}
		return s.convs.SetAvatarShape(ctx, tx, convID, adminID, sh)
	})
	if err != nil {
		return nil, err
	}
	return &sh, nil
}

func (s *groupService) ClearAvatarShape(ctx context.Context, adminID, convID uuid.UUID) error {
	return s.db.WithTx(ctx, func(tx repository.DBTX) error {
		if _, err := s.convs.Lock(ctx, tx, convID); err != nil {
			return err
		}
		if err := s.requireGroupAdmin(ctx, tx, convID, adminID); err != nil {
			return err
		}
		return s.convs.ClearAvatarShape(ctx, tx, convID)
	})
}

func (s *groupService) SetProfileCover(ctx context.Context, adminID, convID uuid.UUID, color, pattern string) (*models.ProfileCover, error) {
	v, err := profilecover.Validate(color, pattern)
	if err != nil {
		return nil, err
	}
	cov := models.ProfileCover{Color: v.Color, Pattern: v.Pattern}
	err = s.db.WithTx(ctx, func(tx repository.DBTX) error {
		if _, err := s.convs.Lock(ctx, tx, convID); err != nil {
			return err
		}
		if err := s.requireGroupAdmin(ctx, tx, convID, adminID); err != nil {
			return err
		}
		return s.convs.SetProfileCover(ctx, tx, convID, adminID, cov)
	})
	if err != nil {
		return nil, err
	}
	return &cov, nil
}

func (s *groupService) ClearProfileCover(ctx context.Context, adminID, convID uuid.UUID) error {
	return s.db.WithTx(ctx, func(tx repository.DBTX) error {
		if _, err := s.convs.Lock(ctx, tx, convID); err != nil {
			return err
		}
		if err := s.requireGroupAdmin(ctx, tx, convID, adminID); err != nil {
			return err
		}
		return s.convs.ClearProfileCover(ctx, tx, convID)
	})
}

func (s *groupService) HandleAccountDeleted(ctx context.Context, userID uuid.UUID) error {
	if err := s.convs.DeletePendingJoinRequestsByUser(ctx, s.db.Q(), userID); err != nil {
		return err
	}
	groupIDs, err := s.convs.UserGroupIDs(ctx, s.db.Q(), userID)
	if err != nil {
		return err
	}
	for _, convID := range groupIDs {
		if err := s.leaveGroupOnAccountDeleted(ctx, convID, userID); err != nil {
			return err
		}
	}
	return nil
}

func (s *groupService) leaveGroupOnAccountDeleted(ctx context.Context, convID, userID uuid.UUID) error {
	return s.db.WithTx(ctx, func(tx repository.DBTX) error {
		conv, err := s.convs.Lock(ctx, tx, convID)
		if err != nil {
			if errors.Is(err, apperror.ErrNotFound) {
				return nil
			}
			return err
		}
		if conv.ConversationType != models.ConversationGroup {
			return nil
		}
		role, err := s.convs.MemberRole(ctx, tx, convID, userID)
		if err != nil {
			if errors.Is(err, apperror.ErrNotFound) {
				return nil
			}
			return err
		}

		nextAdmin, hasOther, err := s.convs.OldestOtherMember(ctx, tx, convID, userID)
		if err != nil {
			return err
		}
		if !hasOther {
			return s.convs.Delete(ctx, tx, convID)
		}

		var promoted *uuid.UUID
		if role == models.RoleAdmin {
			admins, err := s.convs.CountAdmins(ctx, tx, convID)
			if err != nil {
				return err
			}
			if admins <= 1 {
				if _, err := s.convs.SetMemberRole(ctx, tx, convID, nextAdmin, models.RoleAdmin); err != nil {
					return err
				}
				promoted = &nextAdmin
			}
		}

		if _, err := s.convs.RemoveMember(ctx, tx, convID, userID); err != nil {
			return err
		}
		if err := s.system.post(ctx, tx, convID, userID, userID, models.SystemLeft); err != nil {
			return err
		}
		remaining, err := s.convs.MemberIDs(ctx, tx, convID)
		if err != nil {
			return err
		}
		if promoted != nil {
			if err := s.publish(ctx, tx, events.TopicConversationEvents, convID, events.TypeConversationUpdated, events.ConversationUpdatedPayload{
				ConversationID: convID, UpdatedBy: userID, Fields: []string{"member_role"}, TargetUserID: promoted, MemberIDs: remaining,
			}); err != nil {
				return err
			}
		}
		return s.publish(ctx, tx, events.TopicConversationEvents, convID, events.TypeMemberRemoved, events.MemberRemovedPayload{
			ConversationID: convID, UserID: userID, RemovedBy: userID, MemberIDs: remaining,
		})
	})
}
