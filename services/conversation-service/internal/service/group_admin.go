package service

import (
	"context"
	"slices"

	"github.com/google/uuid"

	"github.com/maltira/chavo-project-backend/proto/media"

	"github.com/maltira/chavo-project-backend/services/conversation-service/internal/apperror"
	"github.com/maltira/chavo-project-backend/services/conversation-service/internal/events"
	"github.com/maltira/chavo-project-backend/services/conversation-service/internal/models"
	"github.com/maltira/chavo-project-backend/services/conversation-service/internal/repository"
)

// ModerateGroupInput lists the profile and invite changes selected by a system administrator.
type ModerateGroupInput struct {
	ClearAvatar      bool
	ClearDescription bool
	ClearStatus      bool
	ClearCover       bool
	ClearAvatarShape bool
	MakePrivate      bool
	ResetInvite      bool
}

func (s *groupService) Moderate(ctx context.Context, actorID, convID uuid.UUID, in ModerateGroupInput) ([]string, error) {
	if in == (ModerateGroupInput{}) {
		return nil, apperror.ErrIncorrectData
	}
	var avatars []string
	err := s.db.WithTx(ctx, func(tx repository.DBTX) error {
		conv, err := s.convs.Lock(ctx, tx, convID)
		if err != nil {
			return err
		}
		if conv.ConversationType != models.ConversationGroup {
			return apperror.ErrNotFound
		}
		updates := make(map[string]any)
		var fields []string
		if in.ClearAvatar {
			photos, err := s.avatars.List(ctx, tx, convID)
			if err != nil {
				return err
			}
			for _, photo := range photos {
				url, err := s.avatars.Delete(ctx, tx, convID, &photo.ID)
				if err != nil {
					return err
				}
				avatars = append(avatars, url)
			}
			if conv.AvatarURL != nil && !slices.Contains(avatars, *conv.AvatarURL) {
				avatars = append(avatars, *conv.AvatarURL)
			}
			updates["avatar_url"] = nil
			fields = append(fields, "avatar_url")
		}
		if in.ClearDescription {
			updates["description"] = nil
			fields = append(fields, "description")
		}
		if in.ClearStatus {
			if _, err := s.convs.ClearStatus(ctx, tx, convID); err != nil {
				return err
			}
			fields = append(fields, "status")
		}
		if in.ClearCover {
			if err := s.convs.ClearProfileCover(ctx, tx, convID); err != nil {
				return err
			}
			fields = append(fields, "profile_cover")
		}
		if in.ClearAvatarShape {
			if err := s.convs.ClearAvatarShape(ctx, tx, convID); err != nil {
				return err
			}
			fields = append(fields, "avatar_shape")
		}
		if in.ResetInvite || (in.MakePrivate && conv.Visibility == models.VisibilityPublic) {
			code, err := issueInviteCode(ctx, s.convs, tx, s.cipher)
			if err != nil {
				return err
			}
			if conv.Visibility == models.VisibilityPublic && !in.MakePrivate {
				updates["public_slug"] = code.code
			} else {
				updates["public_slug"] = nil
				updates["invite_token_hash"], updates["invite_token_enc"] = code.hash, code.enc
			}
			fields = append(fields, "slug")
		}
		if in.MakePrivate && conv.Visibility == models.VisibilityPublic {
			updates["visibility"] = models.VisibilityPrivate
			fields = append(fields, "visibility")
		}
		if len(updates) > 0 {
			if err := s.convs.UpdateGroup(ctx, tx, convID, updates); err != nil {
				return err
			}
		}
		if err := queueAvatars(ctx, tx, avatars); err != nil {
			return err
		}
		if len(fields) == 0 {
			return nil
		}
		members, err := s.convs.MemberIDs(ctx, tx, convID)
		if err != nil {
			return err
		}
		return s.publish(ctx, tx, events.TopicConversationEvents, convID, events.TypeConversationUpdated, events.ConversationUpdatedPayload{
			ConversationID: convID, UpdatedBy: actorID, Fields: fields, MemberIDs: members,
		})
	})
	if err != nil {
		return nil, err
	}
	return nil, nil
}

func queueAvatars(ctx context.Context, tx repository.DBTX, urls []string) error {
	keys := make([]string, 0, len(urls)*2)
	for _, url := range urls {
		if name, ok := media.AvatarNameFromURL(url); ok {
			keys = append(keys, media.AvatarKey(name), media.AvatarKey(media.LargeName(name)))
		}
	}
	if len(keys) == 0 {
		return nil
	}
	_, err := tx.Exec(ctx, `INSERT INTO admin_storage_cleanup_jobs (object_key)
		SELECT unnest($1::text[]) ON CONFLICT (object_key) DO NOTHING`, keys)
	return err
}

func (s *groupService) AdminDelete(ctx context.Context, actorID, convID uuid.UUID) error {
	return s.db.WithTx(ctx, func(tx repository.DBTX) error {
		conv, err := s.convs.Lock(ctx, tx, convID)
		if err != nil {
			return err
		}
		if conv.ConversationType != models.ConversationGroup {
			return apperror.ErrNotFound
		}
		photos, err := s.avatars.List(ctx, tx, convID)
		if err != nil {
			return err
		}
		avatars := make([]string, 0, len(photos)+1)
		for _, photo := range photos {
			avatars = append(avatars, photo.URL)
		}
		if conv.AvatarURL != nil {
			avatars = append(avatars, *conv.AvatarURL)
		}
		if err := queueAvatars(ctx, tx, avatars); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO admin_storage_cleanup_jobs(object_key)
			SELECT object_key FROM message_attachments WHERE conversation_id = $1
			UNION SELECT thumb_key FROM message_attachments WHERE conversation_id = $1 AND thumb_key IS NOT NULL
			ON CONFLICT (object_key) DO NOTHING`, convID); err != nil {
			return err
		}
		members, err := s.convs.MemberIDs(ctx, tx, convID)
		if err != nil {
			return err
		}
		if err := s.convs.Delete(ctx, tx, convID); err != nil {
			return err
		}
		return s.publish(ctx, tx, events.TopicConversationEvents, convID, events.TypeConversationDeleted, events.ConversationDeletedPayload{
			ConversationID: convID, ConversationType: models.ConversationGroup, DeletedBy: actorID, ForEveryone: true, MemberIDs: members,
		})
	})
}
