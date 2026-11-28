package grpcserver

import (
	"context"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/maltira/chavo-project-backend/proto/avatarshape"
	avatarshapev1 "github.com/maltira/chavo-project-backend/proto/gen/go/avatarshape/v1"
	conversationv1 "github.com/maltira/chavo-project-backend/proto/gen/go/conversation/v1"
	profilecoverv1 "github.com/maltira/chavo-project-backend/proto/gen/go/profilecover/v1"
	statusv1 "github.com/maltira/chavo-project-backend/proto/gen/go/status/v1"
	"github.com/maltira/chavo-project-backend/proto/grpcx"
	"github.com/maltira/chavo-project-backend/proto/profilecover"
	"github.com/maltira/chavo-project-backend/proto/status"
	"github.com/maltira/chavo-project-backend/services/conversation-service/internal/apperror"
	"github.com/maltira/chavo-project-backend/services/conversation-service/internal/models"
)

// currentUser — пользователь из metadata x-user-id, проставленной Gateway.
func currentUser(ctx context.Context) (uuid.UUID, error) {
	id, err := uuid.Parse(grpcx.IncomingUserID(ctx))
	if err != nil {
		return uuid.Nil, apperror.ErrUnauthorized
	}
	return id, nil
}

func parseID(s string) (uuid.UUID, error) {
	id, err := uuid.Parse(s)
	if err != nil {
		return uuid.Nil, apperror.ErrInvalidUUID
	}
	return id, nil
}

func parseOptionalID(s *string) (*uuid.UUID, error) {
	if s == nil {
		return nil, nil
	}
	id, err := parseID(*s)
	if err != nil {
		return nil, err
	}
	return &id, nil
}

func parseIDs(raw []string) ([]uuid.UUID, error) {
	ids := make([]uuid.UUID, 0, len(raw))
	for _, r := range raw {
		id, err := parseID(r)
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// page ограничивает limit и offset так же, как это делали HTTP-хендлеры.
func page(limit, offset int32, def, max int) (int, int) {
	l := int(limit)
	if l < 1 || l > max {
		l = def
	}
	o := int(offset)
	if o < 0 {
		o = 0
	}
	return l, o
}

func ts(t time.Time) *timestamppb.Timestamp { return timestamppb.New(t) }

func optTS(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return timestamppb.New(*t)
}

func optStr(id *uuid.UUID) *string {
	if id == nil {
		return nil
	}
	s := id.String()
	return &s
}

func strs(ids []uuid.UUID) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = id.String()
	}
	return out
}

func toConversation(c *models.Conversation) *conversationv1.Conversation {
	return &conversationv1.Conversation{
		Id:               c.ID.String(),
		ConversationType: c.ConversationType,
		Visibility:       c.Visibility,
		Name:             c.Name,
		Description:      c.Description,
		AvatarUrl:        c.AvatarURL,
		LastMessageAt:    ts(c.LastMessageAt),
		CreatedAt:        ts(c.CreatedAt),
		UpdatedAt:        ts(c.UpdatedAt),
		Status:           toStatus(c.Status),
		AvatarShape:      toAvatarShape(c.AvatarShape),
		Slug:             c.Slug,
		ProfileCover:     toProfileCover(c.ProfileCover),
	}
}

// toAvatarShape - фигура, убранная из каталога после установки, считается отсутствующей
func toAvatarShape(sh *models.AvatarShape) *avatarshapev1.AvatarShape {
	if sh == nil || !avatarshape.Known(sh.Shape) {
		return nil
	}
	return &avatarshapev1.AvatarShape{Shape: sh.Shape, Color: sh.Color}
}

// toProfileCover - паттерн, убранный из каталога, сбрасывается в пустой (остаётся градиент цвета)
func toProfileCover(cov *models.ProfileCover) *profilecoverv1.ProfileCover {
	if cov == nil {
		return nil
	}
	pattern := cov.Pattern
	if pattern != "" && !profilecover.Known(pattern) {
		pattern = ""
	}
	return &profilecoverv1.ProfileCover{Color: cov.Color, Pattern: pattern}
}

// toStatus: иконка, убранная из каталога после установки, — отсутствие статуса.
func toStatus(st *models.Status) *statusv1.Status {
	if st == nil || !status.KnownIcon(st.Icon) {
		return nil
	}
	out := &statusv1.Status{Icon: st.Icon, Text: st.Text, Background: st.Background, Foreground: st.Foreground}
	if st.ExpiresAt != nil {
		out.ExpiresAt = ts(*st.ExpiresAt)
	}
	return out
}

func toMessage(m *models.Message) *conversationv1.Message {
	if m == nil {
		return nil
	}
	return &conversationv1.Message{
		Id:                  m.ID.String(),
		ConversationId:      m.ConversationID.String(),
		SenderId:            m.SenderID.String(),
		Content:             m.Content,
		ReplyToMessageId:    optStr(m.ReplyToMessageID),
		IsEdited:            m.IsEdited,
		IsDeleted:           m.IsDeleted,
		CreatedAt:           ts(m.CreatedAt),
		UpdatedAt:           optTS(m.UpdatedAt),
		Kind:                m.Kind,
		SystemEvent:         m.SystemEvent,
		TargetId:            optStr(m.TargetID),
		IsForwarded:         m.IsForwarded,
		ForwardedFromUserId: optStr(m.ForwardedFromUserID),
		Entities:            toEntities(m.Entities),
		IsSilent:            m.IsSilent,
		Reactions:           toReactions(m.Reactions),
		LinkPreview:         toLinkPreview(m.LinkPreview),
		Attachments:         toAttachments(m.Attachments),
	}
}

func optInt32(v *int) *int32 {
	if v == nil {
		return nil
	}
	x := int32(*v)
	return &x
}

func optInt(v *int32) *int {
	if v == nil {
		return nil
	}
	x := int(*v)
	return &x
}

func toAttachment(a *models.Attachment) *conversationv1.MessageAttachment {
	if a == nil {
		return nil
	}
	var wf []int32
	if len(a.Waveform) > 0 {
		wf = make([]int32, len(a.Waveform))
		for i, v := range a.Waveform {
			wf[i] = int32(v)
		}
	}
	return &conversationv1.MessageAttachment{
		Id:         a.ID.String(),
		Kind:       a.Kind,
		ObjectKey:  a.ObjectKey,
		ThumbKey:   a.ThumbKey,
		FileName:   a.FileName,
		MimeType:   a.MimeType,
		SizeBytes:  a.SizeBytes,
		Width:      optInt32(a.Width),
		Height:     optInt32(a.Height),
		BlurData:   a.BlurData,
		IsSpoiler:  a.IsSpoiler,
		DurationMs: optInt32(a.DurationMs),
		Waveform:   wf,
	}
}

func toAttachments(in []models.Attachment) []*conversationv1.MessageAttachment {
	out := make([]*conversationv1.MessageAttachment, len(in))
	for i := range in {
		out[i] = toAttachment(&in[i])
	}
	return out
}

func toLinkPreview(lp *models.LinkPreview) *conversationv1.LinkPreview {
	if lp == nil {
		return nil
	}
	return &conversationv1.LinkPreview{
		Url:         lp.URL,
		Title:       lp.Title,
		Description: lp.Description,
		ImageUrl:    lp.ImageURL,
		SiteName:    lp.SiteName,
	}
}

func fromLinkPreview(lp *conversationv1.LinkPreview) *models.LinkPreview {
	if lp == nil {
		return nil
	}
	return &models.LinkPreview{
		URL:         lp.GetUrl(),
		Title:       lp.Title,
		Description: lp.Description,
		ImageURL:    lp.ImageUrl,
		SiteName:    lp.SiteName,
	}
}

func toReactions(in []models.ReactionSummary) []*conversationv1.MessageReaction {
	out := make([]*conversationv1.MessageReaction, len(in))
	for i, r := range in {
		out[i] = &conversationv1.MessageReaction{
			Emoji:   r.Emoji,
			Count:   int32(r.Count),
			Me:      r.Me,
			UserIds: strs(r.UserIDs),
		}
	}
	return out
}

func toEntities(in []models.Entity) []*conversationv1.MessageEntity {
	out := make([]*conversationv1.MessageEntity, len(in))
	for i, e := range in {
		out[i] = &conversationv1.MessageEntity{
			Type:     e.Type,
			Offset:   int32(e.Offset),
			Length:   int32(e.Length),
			Url:      e.URL,
			UserId:   e.UserID,
			Language: e.Language,
		}
	}
	return out
}

func fromEntities(in []*conversationv1.MessageEntity) []models.Entity {
	out := make([]models.Entity, len(in))
	for i, e := range in {
		out[i] = models.Entity{
			Type:     e.GetType(),
			Offset:   int(e.GetOffset()),
			Length:   int(e.GetLength()),
			URL:      e.Url,
			UserID:   e.UserId,
			Language: e.Language,
		}
	}
	return out
}

func toSummary(s *models.ConversationSummary) *conversationv1.ConversationSummary {
	return &conversationv1.ConversationSummary{
		Conversation:        toConversation(&s.Conversation),
		MyRole:              s.MyRole,
		PeerId:              optStr(s.PeerID),
		LastMessage:         toMessage(s.LastMessage),
		UnreadCount:         int32(s.UnreadCount),
		UnreadMentionsCount: int32(s.UnreadMentionsCount),
		LastMessageRead: s.LastMessageRead,
		MembersCount:    int32(s.MembersCount),
		InviteCode:      s.InviteCode,
		MutedUntil:      optTS(s.MutedUntil),
		ArchivedAt:      optTS(s.ArchivedAt),
		PinnedAt:        optTS(s.PinnedAt),
		IsSaved:         s.IsSaved,
	}
}

func toChatSettings(convID uuid.UUID, cs *models.ChatSettings) *conversationv1.ChatSettings {
	return &conversationv1.ChatSettings{
		ConversationId: convID.String(),
		MutedUntil:     optTS(cs.MutedUntil),
		ArchivedAt:     optTS(cs.ArchivedAt),
		PinnedAt:       optTS(cs.PinnedAt),
	}
}

func toMember(m *models.Member) *conversationv1.Member {
	return &conversationv1.Member{
		ConversationId:    m.ConversationID.String(),
		UserId:            m.UserID.String(),
		Role:              m.Role,
		LastReadMessageId: optStr(m.LastReadMessageID),
		JoinedAt:          ts(m.JoinedAt),
	}
}

func toJoinRequest(j *models.JoinRequest) *conversationv1.JoinRequest {
	return &conversationv1.JoinRequest{
		Id:             j.ID.String(),
		ConversationId: j.ConversationID.String(),
		UserId:         j.UserID.String(),
		Status:         j.Status,
		CreatedAt:      ts(j.CreatedAt),
		UpdatedAt:      ts(j.UpdatedAt),
	}
}

func toPinnedMessage(p *models.PinnedMessage) *conversationv1.PinnedMessage {
	return &conversationv1.PinnedMessage{
		Message:  toMessage(&p.Message),
		Scope:    p.Scope,
		PinnedBy: p.PinnedBy.String(),
		PinnedAt: ts(p.PinnedAt),
	}
}
