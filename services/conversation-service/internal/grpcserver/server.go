// Package grpcserver — gRPC-транспорт conversation-service поверх сервисного слоя.
package grpcserver

import (
	"context"

	"github.com/google/uuid"

	conversationv1 "github.com/maltira/chavo-project-backend/proto/gen/go/conversation/v1"
	"github.com/maltira/chavo-project-backend/proto/status"
	"github.com/maltira/chavo-project-backend/services/conversation-service/internal/repository"
	"github.com/maltira/chavo-project-backend/services/conversation-service/internal/service"
)

type Server struct {
	conversationv1.UnimplementedConversationServiceServer
	conversationv1.UnimplementedConversationInternalServiceServer

	convs   service.ConversationService
	groups  service.GroupService
	joins   service.JoinService
	msgs    service.MessageService
	adminDB repository.DBTX
}

func New(convs service.ConversationService, groups service.GroupService, joins service.JoinService, msgs service.MessageService) *Server {
	return &Server{convs: convs, groups: groups, joins: joins, msgs: msgs}
}

func (s *Server) ListConversations(ctx context.Context, req *conversationv1.ListConversationsRequest) (*conversationv1.ListConversationsResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	limit, offset := page(req.GetLimit(), req.GetOffset(), 30, 100)
	items, err := s.convs.List(ctx, user, req.GetArchived(), limit, offset)
	if err != nil {
		return nil, err
	}
	out := make([]*conversationv1.ConversationSummary, len(items))
	for i := range items {
		out[i] = toSummary(&items[i])
	}
	return &conversationv1.ListConversationsResponse{Items: out, Limit: int32(limit), Offset: int32(offset)}, nil
}

func (s *Server) GetConversation(ctx context.Context, req *conversationv1.GetConversationRequest) (*conversationv1.GetConversationResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	convID, err := parseID(req.GetConversationId())
	if err != nil {
		return nil, err
	}
	item, err := s.convs.Get(ctx, user, convID)
	if err != nil {
		return nil, err
	}
	return &conversationv1.GetConversationResponse{Conversation: toSummary(item)}, nil
}

func (s *Server) SearchPublicGroups(ctx context.Context, req *conversationv1.SearchPublicGroupsRequest) (*conversationv1.SearchPublicGroupsResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	limit, offset := page(req.GetLimit(), req.GetOffset(), 8, 100)
	items, err := s.convs.SearchPublicGroups(ctx, user, req.GetQuery(), limit, offset)
	if err != nil {
		return nil, err
	}
	out := make([]*conversationv1.PublicGroup, len(items))
	for i, g := range items {
		out[i] = &conversationv1.PublicGroup{
			Id:           g.ID.String(),
			Name:         g.Name,
			Description:  g.Description,
			AvatarUrl:    g.AvatarURL,
			MembersCount: int32(g.MembersCount),
			IsMember:     g.IsMember,
			Status:       toStatus(g.Status),
			AvatarShape:  toAvatarShape(g.AvatarShape),
			Slug:         g.Slug,
			ProfileCover: toProfileCover(g.ProfileCover),
		}
	}
	return &conversationv1.SearchPublicGroupsResponse{Items: out, Limit: int32(limit), Offset: int32(offset)}, nil
}

func (s *Server) CreateGroup(ctx context.Context, req *conversationv1.CreateGroupRequest) (*conversationv1.CreateGroupResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	members, err := parseIDs(req.GetMemberIds())
	if err != nil {
		return nil, err
	}
	res, err := s.groups.Create(ctx, user, service.CreateGroupInput{
		Name:        req.GetName(),
		Description: req.Description,
		AvatarURL:   req.AvatarUrl,
		Visibility:  req.GetVisibility(),
		Slug:        req.Slug,
		MemberIDs:   members,
	})
	if err != nil {
		return nil, err
	}
	return &conversationv1.CreateGroupResponse{Conversation: toConversation(&res.Conversation), InviteToken: res.InviteToken}, nil
}

func (s *Server) UpdateGroup(ctx context.Context, req *conversationv1.UpdateGroupRequest) (*conversationv1.UpdateGroupResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	convID, err := parseID(req.GetConversationId())
	if err != nil {
		return nil, err
	}
	res, err := s.groups.Update(ctx, user, convID, service.UpdateGroupInput{
		Name:        req.Name,
		Description: req.Description,
		AvatarURL:   req.AvatarUrl,
		Visibility:  req.Visibility,
		Slug:        req.Slug,
	})
	if err != nil {
		return nil, err
	}
	return &conversationv1.UpdateGroupResponse{Conversation: toConversation(&res.Conversation), InviteToken: res.InviteToken}, nil
}

func (s *Server) DeleteConversation(ctx context.Context, req *conversationv1.DeleteConversationRequest) (*conversationv1.DeleteConversationResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	convID, err := parseID(req.GetConversationId())
	if err != nil {
		return nil, err
	}
	if err = s.groups.Delete(ctx, user, convID, req.GetForEveryone()); err != nil {
		return nil, err
	}
	return &conversationv1.DeleteConversationResponse{}, nil
}

func (s *Server) ClearHistory(ctx context.Context, req *conversationv1.ClearHistoryRequest) (*conversationv1.ClearHistoryResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	convID, err := parseID(req.GetConversationId())
	if err != nil {
		return nil, err
	}
	if err = s.convs.ClearHistory(ctx, user, convID); err != nil {
		return nil, err
	}
	return &conversationv1.ClearHistoryResponse{}, nil
}

func (s *Server) JoinGroup(ctx context.Context, req *conversationv1.JoinGroupRequest) (*conversationv1.JoinGroupResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	convID, err := parseID(req.GetConversationId())
	if err != nil {
		return nil, err
	}
	if err = s.groups.Join(ctx, user, convID); err != nil {
		return nil, err
	}
	return &conversationv1.JoinGroupResponse{}, nil
}

func (s *Server) ListMembers(ctx context.Context, req *conversationv1.ListMembersRequest) (*conversationv1.ListMembersResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	convID, err := parseID(req.GetConversationId())
	if err != nil {
		return nil, err
	}
	limit, offset := page(req.GetLimit(), req.GetOffset(), 50, 200)
	items, err := s.groups.ListMembers(ctx, user, convID, limit, offset)
	if err != nil {
		return nil, err
	}
	out := make([]*conversationv1.Member, len(items))
	for i := range items {
		out[i] = toMember(&items[i])
	}
	return &conversationv1.ListMembersResponse{Items: out, Limit: int32(limit), Offset: int32(offset)}, nil
}

func (s *Server) AddMembers(ctx context.Context, req *conversationv1.AddMembersRequest) (*conversationv1.AddMembersResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	convID, err := parseID(req.GetConversationId())
	if err != nil {
		return nil, err
	}
	ids, err := parseIDs(req.GetUserIds())
	if err != nil {
		return nil, err
	}
	if err = s.groups.AddMembers(ctx, user, convID, ids); err != nil {
		return nil, err
	}
	return &conversationv1.AddMembersResponse{}, nil
}

func (s *Server) SetMemberRole(ctx context.Context, req *conversationv1.SetMemberRoleRequest) (*conversationv1.SetMemberRoleResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	convID, err := parseID(req.GetConversationId())
	if err != nil {
		return nil, err
	}
	target, err := parseID(req.GetUserId())
	if err != nil {
		return nil, err
	}
	if err = s.groups.SetRole(ctx, user, convID, target, req.GetRole()); err != nil {
		return nil, err
	}
	return &conversationv1.SetMemberRoleResponse{}, nil
}

func (s *Server) RemoveMember(ctx context.Context, req *conversationv1.RemoveMemberRequest) (*conversationv1.RemoveMemberResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	convID, err := parseID(req.GetConversationId())
	if err != nil {
		return nil, err
	}
	target, err := parseID(req.GetUserId())
	if err != nil {
		return nil, err
	}
	if err = s.groups.RemoveMember(ctx, user, convID, target, req.GetBan()); err != nil {
		return nil, err
	}
	return &conversationv1.RemoveMemberResponse{}, nil
}

func (s *Server) ListBans(ctx context.Context, req *conversationv1.ListBansRequest) (*conversationv1.ListBansResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	convID, err := parseID(req.GetConversationId())
	if err != nil {
		return nil, err
	}
	limit, offset := page(req.GetLimit(), req.GetOffset(), 50, 200)
	items, err := s.groups.ListBans(ctx, user, convID, limit, offset)
	if err != nil {
		return nil, err
	}
	out := make([]*conversationv1.Ban, len(items))
	for i, b := range items {
		out[i] = &conversationv1.Ban{UserId: b.UserID.String(), BannedBy: b.BannedBy.String(), CreatedAt: ts(b.CreatedAt)}
	}
	return &conversationv1.ListBansResponse{Items: out, Limit: int32(limit), Offset: int32(offset)}, nil
}

func (s *Server) Unban(ctx context.Context, req *conversationv1.UnbanRequest) (*conversationv1.UnbanResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	convID, err := parseID(req.GetConversationId())
	if err != nil {
		return nil, err
	}
	target, err := parseID(req.GetUserId())
	if err != nil {
		return nil, err
	}
	if err = s.groups.Unban(ctx, user, convID, target); err != nil {
		return nil, err
	}
	return &conversationv1.UnbanResponse{}, nil
}

func (s *Server) GetInviteInfo(ctx context.Context, req *conversationv1.GetInviteInfoRequest) (*conversationv1.GetInviteInfoResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	info, err := s.joins.InviteInfo(ctx, user, req.GetToken())
	if err != nil {
		return nil, err
	}
	return &conversationv1.GetInviteInfoResponse{Info: &conversationv1.InviteInfo{
		ConversationId: info.ConversationID.String(),
		Visibility:     info.Visibility,
		Slug:           info.Slug,
		Name:           info.Name,
		Description:    info.Description,
		AvatarUrl:      info.AvatarURL,
		MembersCount:   int32(info.MembersCount),
		IsMember:       info.IsMember,
		RequestStatus:  info.RequestStatus,
		Status:         toStatus(info.Status),
		AvatarShape:    toAvatarShape(info.AvatarShape),
		ProfileCover:   toProfileCover(info.ProfileCover),
	}}, nil
}

func (s *Server) RegenerateInvite(ctx context.Context, req *conversationv1.RegenerateInviteRequest) (*conversationv1.RegenerateInviteResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	convID, err := parseID(req.GetConversationId())
	if err != nil {
		return nil, err
	}
	token, err := s.joins.RegenerateInvite(ctx, user, convID)
	if err != nil {
		return nil, err
	}
	return &conversationv1.RegenerateInviteResponse{InviteToken: token}, nil
}

func (s *Server) RequestJoin(ctx context.Context, req *conversationv1.RequestJoinRequest) (*conversationv1.RequestJoinResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	convID, err := parseID(req.GetConversationId())
	if err != nil {
		return nil, err
	}
	jr, err := s.joins.RequestJoin(ctx, user, convID, req.GetInviteToken())
	if err != nil {
		return nil, err
	}
	return &conversationv1.RequestJoinResponse{Request: toJoinRequest(jr)}, nil
}

func (s *Server) ListJoinRequests(ctx context.Context, req *conversationv1.ListJoinRequestsRequest) (*conversationv1.ListJoinRequestsResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	convID, err := parseID(req.GetConversationId())
	if err != nil {
		return nil, err
	}
	limit, offset := page(req.GetLimit(), req.GetOffset(), 50, 200)
	items, err := s.joins.ListRequests(ctx, user, convID, req.GetStatus(), limit, offset)
	if err != nil {
		return nil, err
	}
	out := make([]*conversationv1.JoinRequest, len(items))
	for i := range items {
		out[i] = toJoinRequest(&items[i])
	}
	return &conversationv1.ListJoinRequestsResponse{Items: out, Limit: int32(limit), Offset: int32(offset)}, nil
}

func (s *Server) resolveRequest(ctx context.Context, rawConv, rawReq string, approve bool) error {
	user, err := currentUser(ctx)
	if err != nil {
		return err
	}
	convID, err := parseID(rawConv)
	if err != nil {
		return err
	}
	requestID, err := parseID(rawReq)
	if err != nil {
		return err
	}
	if approve {
		return s.joins.Approve(ctx, user, convID, requestID)
	}
	return s.joins.Reject(ctx, user, convID, requestID)
}

func (s *Server) ApproveJoinRequest(ctx context.Context, req *conversationv1.ApproveJoinRequestRequest) (*conversationv1.ApproveJoinRequestResponse, error) {
	if err := s.resolveRequest(ctx, req.GetConversationId(), req.GetRequestId(), true); err != nil {
		return nil, err
	}
	return &conversationv1.ApproveJoinRequestResponse{}, nil
}

func (s *Server) RejectJoinRequest(ctx context.Context, req *conversationv1.RejectJoinRequestRequest) (*conversationv1.RejectJoinRequestResponse, error) {
	if err := s.resolveRequest(ctx, req.GetConversationId(), req.GetRequestId(), false); err != nil {
		return nil, err
	}
	return &conversationv1.RejectJoinRequestResponse{}, nil
}

func (s *Server) SendMessage(ctx context.Context, req *conversationv1.SendMessageRequest) (*conversationv1.SendMessageResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	convID, err := parseOptionalID(req.ConversationId)
	if err != nil {
		return nil, err
	}
	recipient, err := parseOptionalID(req.RecipientId)
	if err != nil {
		return nil, err
	}
	reply, err := parseOptionalID(req.ReplyToMessageId)
	if err != nil {
		return nil, err
	}
	attIDs, err := parseIDs(req.GetAttachmentIds())
	if err != nil {
		return nil, err
	}
	spoilerIDs, err := parseIDs(req.GetSpoilerAttachmentIds())
	if err != nil {
		return nil, err
	}
	msg, err := s.msgs.Send(ctx, user, service.SendMessageInput{
		ConversationID:       convID,
		RecipientID:          recipient,
		Content:              req.GetContent(),
		ReplyToMessageID:     reply,
		Entities:             fromEntities(req.GetEntities()),
		IsSilent:             req.GetIsSilent(),
		LinkPreview:          fromLinkPreview(req.GetLinkPreview()),
		AttachmentIDs:        attIDs,
		SpoilerAttachmentIDs: spoilerIDs,
	})
	if err != nil {
		return nil, err
	}
	return &conversationv1.SendMessageResponse{Message: toMessage(msg)}, nil
}

func (s *Server) GetMessage(ctx context.Context, req *conversationv1.GetMessageRequest) (*conversationv1.GetMessageResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	msgID, err := parseID(req.GetMessageId())
	if err != nil {
		return nil, err
	}
	msg, err := s.msgs.Get(ctx, user, msgID)
	if err != nil {
		return nil, err
	}
	return &conversationv1.GetMessageResponse{Message: toMessage(msg)}, nil
}

func (s *Server) ListMessages(ctx context.Context, req *conversationv1.ListMessagesRequest) (*conversationv1.ListMessagesResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	convID, err := parseID(req.GetConversationId())
	if err != nil {
		return nil, err
	}
	before, err := parseOptionalID(req.Before)
	if err != nil {
		return nil, err
	}
	after, err := parseOptionalID(req.After)
	if err != nil {
		return nil, err
	}
	around, err := parseOptionalID(req.Around)
	if err != nil {
		return nil, err
	}
	limit, _ := page(req.GetLimit(), 0, 50, 100)
	res, err := s.msgs.ListPage(ctx, user, convID, service.ListMessagesQuery{
		Before: before,
		After:  after,
		Around: around,
		Limit:  limit,
	})
	if err != nil {
		return nil, err
	}
	out := make([]*conversationv1.Message, len(res.Items))
	for i := range res.Items {
		out[i] = toMessage(&res.Items[i])
	}
	resp := &conversationv1.ListMessagesResponse{
		Items:    out,
		Limit:    int32(limit),
		HasOlder: res.HasOlder,
		HasNewer: res.HasNewer,
	}
	if len(res.Items) > 0 {
		if res.HasOlder {
			resp.NextBefore = optStr(&res.Items[len(res.Items)-1].ID)
		}
		if res.HasNewer {
			resp.NextAfter = optStr(&res.Items[0].ID)
		}
	}
	return resp, nil
}

func (s *Server) EditMessage(ctx context.Context, req *conversationv1.EditMessageRequest) (*conversationv1.EditMessageResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	msgID, err := parseID(req.GetMessageId())
	if err != nil {
		return nil, err
	}
	msg, err := s.msgs.Edit(ctx, user, msgID, req.GetContent(), fromEntities(req.GetEntities()), fromLinkPreview(req.GetLinkPreview()))
	if err != nil {
		return nil, err
	}
	return &conversationv1.EditMessageResponse{Message: toMessage(msg)}, nil
}

func (s *Server) DeleteMessage(ctx context.Context, req *conversationv1.DeleteMessageRequest) (*conversationv1.DeleteMessageResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	msgID, err := parseID(req.GetMessageId())
	if err != nil {
		return nil, err
	}
	if err = s.msgs.Delete(ctx, user, msgID); err != nil {
		return nil, err
	}
	return &conversationv1.DeleteMessageResponse{}, nil
}

func (s *Server) DeleteMessages(ctx context.Context, req *conversationv1.DeleteMessagesRequest) (*conversationv1.DeleteMessagesResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	msgIDs, err := parseIDs(req.GetMessageIds())
	if err != nil {
		return nil, err
	}
	if err = s.msgs.DeleteBatch(ctx, user, msgIDs); err != nil {
		return nil, err
	}
	return &conversationv1.DeleteMessagesResponse{}, nil
}

func (s *Server) MarkRead(ctx context.Context, req *conversationv1.MarkReadRequest) (*conversationv1.MarkReadResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	convID, err := parseID(req.GetConversationId())
	if err != nil {
		return nil, err
	}
	msgID, err := parseID(req.GetMessageId())
	if err != nil {
		return nil, err
	}
	if err = s.msgs.MarkRead(ctx, user, convID, msgID); err != nil {
		return nil, err
	}
	return &conversationv1.MarkReadResponse{}, nil
}

func (s *Server) ListReaders(ctx context.Context, req *conversationv1.ListReadersRequest) (*conversationv1.ListReadersResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	convID, err := parseID(req.GetConversationId())
	if err != nil {
		return nil, err
	}
	msgID, err := parseID(req.GetMessageId())
	if err != nil {
		return nil, err
	}
	ids, err := s.msgs.Readers(ctx, user, convID, msgID)
	if err != nil {
		return nil, err
	}
	return &conversationv1.ListReadersResponse{UserIds: strs(ids)}, nil
}

// --- internal ---

func (s *Server) ListDirectPeers(ctx context.Context, req *conversationv1.ListDirectPeersRequest) (*conversationv1.ListDirectPeersResponse, error) {
	user, err := parseID(req.GetUserId())
	if err != nil {
		return nil, err
	}
	ids, err := s.convs.DirectPeers(ctx, user)
	if err != nil {
		return nil, err
	}
	return &conversationv1.ListDirectPeersResponse{UserIds: strs(ids)}, nil
}

func (s *Server) ListMemberIDs(ctx context.Context, req *conversationv1.ListMemberIDsRequest) (*conversationv1.ListMemberIDsResponse, error) {
	convID, err := parseID(req.GetConversationId())
	if err != nil {
		return nil, err
	}
	user, err := parseID(req.GetUserId())
	if err != nil {
		return nil, err
	}
	ids, err := s.convs.MemberIDs(ctx, user, convID)
	if err != nil {
		return nil, err
	}
	return &conversationv1.ListMemberIDsResponse{UserIds: strs(ids)}, nil
}

func (s *Server) CreateAttachment(ctx context.Context, req *conversationv1.CreateAttachmentRequest) (*conversationv1.CreateAttachmentResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	var waveform []int
	if rawWF := req.GetWaveform(); len(rawWF) > 0 {
		waveform = make([]int, len(rawWF))
		for i, v := range rawWF {
			waveform[i] = int(v)
		}
	}
	att, err := s.msgs.CreateAttachment(ctx, user, service.CreateAttachmentInput{
		Kind:       req.GetKind(),
		ObjectKey:  req.GetObjectKey(),
		ThumbKey:   req.ThumbKey,
		FileName:   req.GetFileName(),
		MimeType:   req.GetMimeType(),
		SizeBytes:  req.GetSizeBytes(),
		Width:      optInt(req.Width),
		Height:     optInt(req.Height),
		BlurData:   req.BlurData,
		DurationMs: optInt(req.DurationMs),
		Waveform:   waveform,
	})
	if err != nil {
		return nil, err
	}
	return &conversationv1.CreateAttachmentResponse{Attachment: toAttachment(att)}, nil
}

func (s *Server) GetAttachment(ctx context.Context, req *conversationv1.GetAttachmentRequest) (*conversationv1.GetAttachmentResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	attID, err := parseID(req.GetAttachmentId())
	if err != nil {
		return nil, err
	}
	att, err := s.msgs.GetAttachment(ctx, user, attID)
	if err != nil {
		return nil, err
	}
	return &conversationv1.GetAttachmentResponse{Attachment: toAttachment(att)}, nil
}

func (s *Server) DeletePendingAttachment(ctx context.Context, req *conversationv1.DeletePendingAttachmentRequest) (*conversationv1.DeletePendingAttachmentResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	attID, err := parseID(req.GetAttachmentId())
	if err != nil {
		return nil, err
	}
	objKey, thumbKey, err := s.msgs.DeletePendingAttachment(ctx, user, attID)
	if err != nil {
		return nil, err
	}
	return &conversationv1.DeletePendingAttachmentResponse{ObjectKey: objKey, ThumbKey: thumbKey}, nil
}

func (s *Server) GetAttachmentInternal(ctx context.Context, req *conversationv1.GetAttachmentInternalRequest) (*conversationv1.GetAttachmentInternalResponse, error) {
	attID, err := parseID(req.GetAttachmentId())
	if err != nil {
		return nil, err
	}
	att, err := s.msgs.GetAttachmentInternal(ctx, attID)
	if err != nil {
		return nil, err
	}
	return &conversationv1.GetAttachmentInternalResponse{Attachment: toAttachment(att)}, nil
}

func (s *Server) AddReaction(ctx context.Context, req *conversationv1.AddReactionRequest) (*conversationv1.AddReactionResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	msgID, err := parseID(req.GetMessageId())
	if err != nil {
		return nil, err
	}
	items, err := s.msgs.AddReaction(ctx, user, msgID, req.GetEmoji())
	if err != nil {
		return nil, err
	}
	return &conversationv1.AddReactionResponse{Reactions: toReactions(items)}, nil
}

func (s *Server) RemoveReaction(ctx context.Context, req *conversationv1.RemoveReactionRequest) (*conversationv1.RemoveReactionResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	msgID, err := parseID(req.GetMessageId())
	if err != nil {
		return nil, err
	}
	items, err := s.msgs.RemoveReaction(ctx, user, msgID, req.GetEmoji())
	if err != nil {
		return nil, err
	}
	return &conversationv1.RemoveReactionResponse{Reactions: toReactions(items)}, nil
}

func (s *Server) SetGroupStatus(ctx context.Context, req *conversationv1.SetGroupStatusRequest) (*conversationv1.SetGroupStatusResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	convID, err := parseID(req.GetConversationId())
	if err != nil {
		return nil, err
	}
	st, err := s.groups.SetStatus(ctx, user, convID, status.Input{
		Icon: req.GetIcon(), Text: req.GetText(), Background: req.GetBackground(), Foreground: req.GetForeground(),
		Duration: req.GetDuration(),
	})
	if err != nil {
		return nil, err
	}
	return &conversationv1.SetGroupStatusResponse{Status: toStatus(st)}, nil
}

func (s *Server) ClearGroupStatus(ctx context.Context, req *conversationv1.ClearGroupStatusRequest) (*conversationv1.ClearGroupStatusResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	convID, err := parseID(req.GetConversationId())
	if err != nil {
		return nil, err
	}
	if err := s.groups.ClearStatus(ctx, user, convID); err != nil {
		return nil, err
	}
	return &conversationv1.ClearGroupStatusResponse{}, nil
}

func (s *Server) SetGroupAvatarShape(ctx context.Context, req *conversationv1.SetGroupAvatarShapeRequest) (*conversationv1.SetGroupAvatarShapeResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	convID, err := parseID(req.GetConversationId())
	if err != nil {
		return nil, err
	}
	sh, err := s.groups.SetAvatarShape(ctx, user, convID, req.GetShape(), req.GetColor())
	if err != nil {
		return nil, err
	}
	return &conversationv1.SetGroupAvatarShapeResponse{AvatarShape: toAvatarShape(sh)}, nil
}

func (s *Server) ClearGroupAvatarShape(ctx context.Context, req *conversationv1.ClearGroupAvatarShapeRequest) (*conversationv1.ClearGroupAvatarShapeResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	convID, err := parseID(req.GetConversationId())
	if err != nil {
		return nil, err
	}
	if err := s.groups.ClearAvatarShape(ctx, user, convID); err != nil {
		return nil, err
	}
	return &conversationv1.ClearGroupAvatarShapeResponse{}, nil
}

func (s *Server) SetGroupProfileCover(ctx context.Context, req *conversationv1.SetGroupProfileCoverRequest) (*conversationv1.SetGroupProfileCoverResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	convID, err := parseID(req.GetConversationId())
	if err != nil {
		return nil, err
	}
	cov, err := s.groups.SetProfileCover(ctx, user, convID, req.GetColor(), req.GetPattern())
	if err != nil {
		return nil, err
	}
	return &conversationv1.SetGroupProfileCoverResponse{ProfileCover: toProfileCover(cov)}, nil
}

func (s *Server) ClearGroupProfileCover(ctx context.Context, req *conversationv1.ClearGroupProfileCoverRequest) (*conversationv1.ClearGroupProfileCoverResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	convID, err := parseID(req.GetConversationId())
	if err != nil {
		return nil, err
	}
	if err := s.groups.ClearProfileCover(ctx, user, convID); err != nil {
		return nil, err
	}
	return &conversationv1.ClearGroupProfileCoverResponse{}, nil
}

func (s *Server) SetChatMute(ctx context.Context, req *conversationv1.SetChatMuteRequest) (*conversationv1.SetChatMuteResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	convID, err := parseID(req.GetConversationId())
	if err != nil {
		return nil, err
	}
	cs, err := s.convs.SetMute(ctx, user, convID, req.Duration)
	if err != nil {
		return nil, err
	}
	return &conversationv1.SetChatMuteResponse{Settings: toChatSettings(convID, cs)}, nil
}

func (s *Server) SetChatArchived(ctx context.Context, req *conversationv1.SetChatArchivedRequest) (*conversationv1.SetChatArchivedResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	convID, err := parseID(req.GetConversationId())
	if err != nil {
		return nil, err
	}
	cs, err := s.convs.SetArchived(ctx, user, convID, req.GetArchived())
	if err != nil {
		return nil, err
	}
	return &conversationv1.SetChatArchivedResponse{Settings: toChatSettings(convID, cs)}, nil
}

func (s *Server) SetChatPinned(ctx context.Context, req *conversationv1.SetChatPinnedRequest) (*conversationv1.SetChatPinnedResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	convID, err := parseID(req.GetConversationId())
	if err != nil {
		return nil, err
	}
	cs, err := s.convs.SetPinned(ctx, user, convID, req.GetPinned())
	if err != nil {
		return nil, err
	}
	return &conversationv1.SetChatPinnedResponse{Settings: toChatSettings(convID, cs)}, nil
}

func (s *Server) ListPins(ctx context.Context, req *conversationv1.ListPinsRequest) (*conversationv1.ListPinsResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	convID, err := parseID(req.GetConversationId())
	if err != nil {
		return nil, err
	}
	pins, err := s.msgs.ListPins(ctx, user, convID)
	if err != nil {
		return nil, err
	}
	out := make([]*conversationv1.PinnedMessage, len(pins))
	for i := range pins {
		out[i] = toPinnedMessage(&pins[i])
	}
	return &conversationv1.ListPinsResponse{Items: out}, nil
}

func (s *Server) PinMessage(ctx context.Context, req *conversationv1.PinMessageRequest) (*conversationv1.PinMessageResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	convID, err := parseID(req.GetConversationId())
	if err != nil {
		return nil, err
	}
	msgID, err := parseID(req.GetMessageId())
	if err != nil {
		return nil, err
	}
	pin, err := s.msgs.PinMessage(ctx, user, convID, msgID, req.GetScope())
	if err != nil {
		return nil, err
	}
	return &conversationv1.PinMessageResponse{Pin: toPinnedMessage(pin)}, nil
}

func (s *Server) UnpinMessage(ctx context.Context, req *conversationv1.UnpinMessageRequest) (*conversationv1.UnpinMessageResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	convID, err := parseID(req.GetConversationId())
	if err != nil {
		return nil, err
	}
	msgID, err := parseID(req.GetMessageId())
	if err != nil {
		return nil, err
	}
	if err = s.msgs.UnpinMessage(ctx, user, convID, msgID, req.GetScope()); err != nil {
		return nil, err
	}
	return &conversationv1.UnpinMessageResponse{}, nil
}

func (s *Server) ForwardMessages(ctx context.Context, req *conversationv1.ForwardMessagesRequest) (*conversationv1.ForwardMessagesResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	msgIDs, err := parseIDs(req.GetMessageIds())
	if err != nil {
		return nil, err
	}
	convIDs, err := parseIDs(req.GetConversationIds())
	if err != nil {
		return nil, err
	}
	results, err := s.msgs.Forward(ctx, user, service.ForwardInput{
		MessageIDs: msgIDs, ConversationIDs: convIDs, ToSaved: req.GetToSaved(), HideAuthor: req.GetHideAuthor(),
	})
	if err != nil {
		return nil, err
	}
	out := make([]*conversationv1.ForwardedChat, len(results))
	for i := range results {
		msgs := make([]*conversationv1.Message, len(results[i].Messages))
		for j := range results[i].Messages {
			msgs[j] = toMessage(&results[i].Messages[j])
		}
		out[i] = &conversationv1.ForwardedChat{ConversationId: results[i].ConversationID.String(), Messages: msgs}
	}
	return &conversationv1.ForwardMessagesResponse{Items: out}, nil
}

func (s *Server) ListGroupAvatars(ctx context.Context, req *conversationv1.ListGroupAvatarsRequest) (*conversationv1.ListGroupAvatarsResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	convID, err := parseID(req.GetConversationId())
	if err != nil {
		return nil, err
	}
	photos, err := s.groups.ListAvatars(ctx, user, convID)
	if err != nil {
		return nil, err
	}
	out := make([]*conversationv1.AvatarPhoto, len(photos))
	for i, p := range photos {
		out[i] = &conversationv1.AvatarPhoto{Id: p.ID.String(), AvatarUrl: p.URL, CreatedAt: ts(p.CreatedAt), IsCurrent: p.IsCurrent}
	}
	return &conversationv1.ListGroupAvatarsResponse{Items: out}, nil
}

func (s *Server) AddGroupAvatar(ctx context.Context, req *conversationv1.AddGroupAvatarRequest) (*conversationv1.AddGroupAvatarResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	convID, err := parseID(req.GetConversationId())
	if err != nil {
		return nil, err
	}
	evicted, err := s.groups.AddAvatar(ctx, user, convID, req.GetAvatarUrl())
	if err != nil {
		return nil, err
	}
	return &conversationv1.AddGroupAvatarResponse{EvictedUrls: evicted}, nil
}

func (s *Server) SelectGroupAvatar(ctx context.Context, req *conversationv1.SelectGroupAvatarRequest) (*conversationv1.SelectGroupAvatarResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	convID, err := parseID(req.GetConversationId())
	if err != nil {
		return nil, err
	}
	photoID, err := parseID(req.GetAvatarId())
	if err != nil {
		return nil, err
	}
	if err = s.groups.SelectAvatar(ctx, user, convID, photoID); err != nil {
		return nil, err
	}
	return &conversationv1.SelectGroupAvatarResponse{}, nil
}

func (s *Server) DeleteGroupAvatar(ctx context.Context, req *conversationv1.DeleteGroupAvatarRequest) (*conversationv1.DeleteGroupAvatarResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	convID, err := parseID(req.GetConversationId())
	if err != nil {
		return nil, err
	}
	var photoID *uuid.UUID
	if req.AvatarId != nil {
		id, err := parseID(req.GetAvatarId())
		if err != nil {
			return nil, err
		}
		photoID = &id
	}
	removed, err := s.groups.DeleteAvatar(ctx, user, convID, photoID)
	if err != nil {
		return nil, err
	}
	return &conversationv1.DeleteGroupAvatarResponse{RemovedUrl: &removed}, nil
}

func (s *Server) ListUnreadMentions(ctx context.Context, req *conversationv1.ListUnreadMentionsRequest) (*conversationv1.ListUnreadMentionsResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	convID, err := parseID(req.GetConversationId())
	if err != nil {
		return nil, err
	}
	limit, _ := page(req.GetLimit(), 0, 50, 100)
	ids, err := s.msgs.ListUnreadMentions(ctx, user, convID, limit)
	if err != nil {
		return nil, err
	}
	return &conversationv1.ListUnreadMentionsResponse{MessageIds: strs(ids)}, nil
}

func (s *Server) ListConversationAttachments(ctx context.Context, req *conversationv1.ListConversationAttachmentsRequest) (*conversationv1.ListConversationAttachmentsResponse, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	convID, err := parseID(req.GetConversationId())
	if err != nil {
		return nil, err
	}
	var beforeID *uuid.UUID
	if req.BeforeId != nil && *req.BeforeId != "" {
		id, err := parseID(*req.BeforeId)
		if err != nil {
			return nil, err
		}
		beforeID = &id
	}
	limit, _ := page(req.GetLimit(), 0, 40, 100)
	items, nextBefore, err := s.msgs.ListConversationAttachments(ctx, user, convID, req.GetKind(), beforeID, limit)
	if err != nil {
		return nil, err
	}
	out := make([]*conversationv1.ConversationAttachmentItem, len(items))
	for i := range items {
		out[i] = &conversationv1.ConversationAttachmentItem{
			Attachment: toAttachment(&items[i].Attachment),
			MessageId:  items[i].MessageID.String(),
			SenderId:   items[i].SenderID.String(),
			CreatedAt:  ts(items[i].CreatedAt),
		}
	}
	res := &conversationv1.ListConversationAttachmentsResponse{Items: out}
	if nextBefore != nil {
		s := nextBefore.String()
		res.NextBefore = &s
	}
	return res, nil
}
