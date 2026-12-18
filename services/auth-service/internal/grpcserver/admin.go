package grpcserver

import (
	"context"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	authv1 "github.com/maltira/chavo-project-backend/proto/gen/go/auth/v1"
	"github.com/maltira/chavo-project-backend/services/auth-service/internal/apperror"
	"github.com/maltira/chavo-project-backend/services/auth-service/internal/models"
	"github.com/maltira/chavo-project-backend/services/auth-service/internal/repository"
	"github.com/maltira/chavo-project-backend/services/auth-service/internal/service"
)

type AdminServer struct {
	authv1.UnimplementedAuthAdminServiceServer
	admin service.AdminService
}

func NewAdmin(admin service.AdminService) *AdminServer {
	return &AdminServer{admin: admin}
}

func toProtoAdminUser(u *models.AdminAuthUser, now time.Time) *authv1.AdminAuthUser {
	if u == nil {
		return nil
	}
	out := &authv1.AdminAuthUser{
		Id:              u.ID.String(),
		Email:           u.Email,
		EmailVerified:   u.EmailVerified,
		TwoFactorMethod: u.TwoFactorMethod,
		Role:            u.Role,
		IsBanned:        u.IsBanned(now),
		BanReason:       u.BanReason,
		CreatedAt:       timestamppb.New(u.CreatedAt),
		UpdatedAt:       timestamppb.New(u.UpdatedAt),
		ActiveSessions:  u.ActiveSessions,
	}
	if u.BannedAt != nil {
		out.BannedAt = timestamppb.New(*u.BannedAt)
	}
	if u.BannedUntil != nil {
		out.BannedUntil = timestamppb.New(*u.BannedUntil)
	}
	if u.BannedBy != nil {
		s := u.BannedBy.String()
		out.BannedBy = &s
	}
	if u.DeletedAt != nil {
		out.DeletedAt = timestamppb.New(*u.DeletedAt)
	}
	return out
}

func (s *AdminServer) GetUserRole(ctx context.Context, req *authv1.GetUserRoleRequest) (*authv1.GetUserRoleResponse, error) {
	uid, err := uuid.Parse(req.GetUserId())
	if err != nil {
		return nil, apperror.ErrIncorrectData
	}
	u, err := s.admin.GetUserRole(ctx, uid)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	resp := &authv1.GetUserRoleResponse{
		Role:      u.Role,
		IsBanned:  u.IsBanned(now),
		BanReason: u.BanReason,
	}
	if u.BannedUntil != nil {
		resp.BannedUntil = timestamppb.New(*u.BannedUntil)
	}
	return resp, nil
}

func (s *AdminServer) GetAuthStats(ctx context.Context, req *authv1.GetAuthStatsRequest) (*authv1.GetAuthStatsResponse, error) {
	st, err := s.admin.GetStats(ctx, int(req.GetDays()))
	if err != nil {
		return nil, err
	}
	daily := make([]*authv1.AuthDailyCount, len(st.RegistrationsByDay))
	for i, d := range st.RegistrationsByDay {
		daily[i] = &authv1.AuthDailyCount{Date: d.Date, Count: d.Count}
	}
	return &authv1.GetAuthStatsResponse{
		TotalUsers:         st.TotalUsers,
		VerifiedUsers:      st.VerifiedUsers,
		BannedUsers:        st.BannedUsers,
		DeletedUsers:       st.DeletedUsers,
		TotpUsers:          st.TOTPUsers,
		AdminUsers:         st.AdminUsers,
		NewUsers_24H:       st.NewUsers24h,
		NewUsers_7D:        st.NewUsers7d,
		ActiveSessions:     st.ActiveSessions,
		PendingOutbox:      st.PendingOutbox,
		FailedOutbox:       st.FailedOutbox,
		RegistrationsByDay: daily,
	}, nil
}

func (s *AdminServer) AdminListUsers(ctx context.Context, req *authv1.AdminListUsersRequest) (*authv1.AdminListUsersResponse, error) {
	ids := make([]uuid.UUID, 0, len(req.GetUserIds()))
	for _, raw := range req.GetUserIds() {
		if id, err := uuid.Parse(raw); err == nil {
			ids = append(ids, id)
		}
	}
	items, total, err := s.admin.ListUsers(ctx, repository.AdminListUsersFilter{
		Query:             req.GetQuery(),
		Filter:            req.GetFilter(),
		UserIDs:           ids,
		RestrictToUserIDs: req.GetRestrictToUserIds(),
		Limit:             int(req.GetLimit()),
		Offset:            int(req.GetOffset()),
	})
	if err != nil {
		return nil, err
	}
	now := time.Now()
	out := make([]*authv1.AdminAuthUser, len(items))
	for i := range items {
		out[i] = toProtoAdminUser(&items[i], now)
	}
	return &authv1.AdminListUsersResponse{Items: out, Total: total}, nil
}

func (s *AdminServer) AdminGetUser(ctx context.Context, req *authv1.AdminGetUserRequest) (*authv1.AdminGetUserResponse, error) {
	uid, err := uuid.Parse(req.GetUserId())
	if err != nil {
		return nil, apperror.ErrIncorrectData
	}
	user, sessions, err := s.admin.GetUser(ctx, uid)
	if err != nil {
		return nil, err
	}
	outSessions := make([]*authv1.Session, len(sessions))
	for i, rt := range sessions {
		outSessions[i] = &authv1.Session{
			Id:         rt.ID.String(),
			DeviceName: rt.DeviceName,
			UserAgent:  rt.UserAgent,
			IpAddress:  rt.IPAddress,
			CreatedAt:  timestamppb.New(rt.CreatedAt),
			ExpiresAt:  timestamppb.New(rt.ExpiresAt),
		}
	}
	return &authv1.AdminGetUserResponse{
		User:     toProtoAdminUser(user, time.Now()),
		Sessions: outSessions,
	}, nil
}

func (s *AdminServer) AdminBanUser(ctx context.Context, req *authv1.AdminBanUserRequest) (*authv1.AdminBanUserResponse, error) {
	uid, err := uuid.Parse(req.GetUserId())
	if err != nil {
		return nil, apperror.ErrIncorrectData
	}
	actorID, err := uuid.Parse(req.GetActorId())
	if err != nil {
		return nil, apperror.ErrIncorrectData
	}
	u, err := s.admin.BanUser(ctx, uid, actorID, req.GetReason(), req.GetDurationSeconds(), req.GetIpAddress())
	if err != nil {
		return nil, err
	}
	return &authv1.AdminBanUserResponse{User: toProtoAdminUser(u, time.Now())}, nil
}

func (s *AdminServer) AdminUnbanUser(ctx context.Context, req *authv1.AdminUnbanUserRequest) (*authv1.AdminUnbanUserResponse, error) {
	uid, err := uuid.Parse(req.GetUserId())
	if err != nil {
		return nil, apperror.ErrIncorrectData
	}
	actorID, err := uuid.Parse(req.GetActorId())
	if err != nil {
		return nil, apperror.ErrIncorrectData
	}
	u, err := s.admin.UnbanUser(ctx, uid, actorID, req.GetReason(), req.GetIpAddress())
	if err != nil {
		return nil, err
	}
	return &authv1.AdminUnbanUserResponse{User: toProtoAdminUser(u, time.Now())}, nil
}

func (s *AdminServer) AdminRevokeUserSessions(ctx context.Context, req *authv1.AdminRevokeUserSessionsRequest) (*authv1.AdminRevokeUserSessionsResponse, error) {
	uid, err := uuid.Parse(req.GetUserId())
	if err != nil {
		return nil, apperror.ErrIncorrectData
	}
	actorID, err := uuid.Parse(req.GetActorId())
	if err != nil {
		return nil, apperror.ErrIncorrectData
	}
	cnt, err := s.admin.RevokeUserSessions(ctx, uid, actorID, req.GetReason(), req.GetIpAddress())
	if err != nil {
		return nil, err
	}
	return &authv1.AdminRevokeUserSessionsResponse{RevokedCount: cnt}, nil
}

func (s *AdminServer) AdminResetUserTOTP(ctx context.Context, req *authv1.AdminResetUserTOTPRequest) (*authv1.AdminResetUserTOTPResponse, error) {
	uid, err := uuid.Parse(req.GetUserId())
	if err != nil {
		return nil, apperror.ErrIncorrectData
	}
	actorID, err := uuid.Parse(req.GetActorId())
	if err != nil {
		return nil, apperror.ErrIncorrectData
	}
	if err = s.admin.ResetUserTOTP(ctx, uid, actorID, req.GetReason(), req.GetIpAddress()); err != nil {
		return nil, err
	}
	return &authv1.AdminResetUserTOTPResponse{}, nil
}

func (s *AdminServer) AdminSetUserRole(ctx context.Context, req *authv1.AdminSetUserRoleRequest) (*authv1.AdminSetUserRoleResponse, error) {
	uid, err := uuid.Parse(req.GetUserId())
	if err != nil {
		return nil, apperror.ErrIncorrectData
	}
	actorID, err := uuid.Parse(req.GetActorId())
	if err != nil {
		return nil, apperror.ErrIncorrectData
	}
	u, err := s.admin.SetUserRole(ctx, uid, actorID, req.GetRole(), req.GetReason(), req.GetIpAddress())
	if err != nil {
		return nil, err
	}
	return &authv1.AdminSetUserRoleResponse{User: toProtoAdminUser(u, time.Now())}, nil
}

func (s *AdminServer) RecordAuditLog(ctx context.Context, req *authv1.RecordAuditLogRequest) (*authv1.RecordAuditLogResponse, error) {
	actorID, err := uuid.Parse(req.GetActorId())
	if err != nil {
		return nil, apperror.ErrIncorrectData
	}
	id, err := s.admin.RecordAuditLog(ctx, &models.AuditLogEntry{
		ActorID:     actorID,
		Action:      req.GetAction(),
		TargetType:  req.GetTargetType(),
		TargetID:    req.GetTargetId(),
		Reason:      req.Reason,
		DetailsJSON: req.DetailsJson,
		IPAddress:   req.IpAddress,
	})
	if err != nil {
		return nil, err
	}
	return &authv1.RecordAuditLogResponse{Id: id}, nil
}

func (s *AdminServer) ListAuditLogs(ctx context.Context, req *authv1.ListAuditLogsRequest) (*authv1.ListAuditLogsResponse, error) {
	var actorPtr *uuid.UUID
	if raw := req.GetActorId(); raw != "" {
		parsed, err := uuid.Parse(raw)
		if err != nil {
			return nil, apperror.ErrIncorrectData
		}
		actorPtr = &parsed
	}
	items, total, err := s.admin.ListAuditLogs(ctx, repository.AdminAuditFilter{
		Action:     req.GetAction(),
		TargetType: req.GetTargetType(),
		ActorID:    actorPtr,
		Query:      req.GetQuery(),
		Limit:      int(req.GetLimit()),
		Offset:     int(req.GetOffset()),
	})
	if err != nil {
		return nil, err
	}
	out := make([]*authv1.AuditLogEntry, len(items))
	for i, e := range items {
		out[i] = &authv1.AuditLogEntry{
			Id:          e.ID,
			ActorId:     e.ActorID.String(),
			Action:      e.Action,
			TargetType:  e.TargetType,
			TargetId:    e.TargetID,
			Reason:      e.Reason,
			DetailsJson: e.DetailsJSON,
			IpAddress:   e.IPAddress,
			CreatedAt:   timestamppb.New(e.CreatedAt),
		}
	}
	return &authv1.ListAuditLogsResponse{Items: out, Total: total}, nil
}
