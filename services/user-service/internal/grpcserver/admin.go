package grpcserver

import (
	"context"

	"github.com/google/uuid"

	userv1 "github.com/maltira/chavo-project-backend/proto/gen/go/user/v1"
	"github.com/maltira/chavo-project-backend/services/user-service/internal/apperror"
	"github.com/maltira/chavo-project-backend/services/user-service/internal/models"
)

func (s *Server) adminProfilesToProto(ctx context.Context, items []models.Profile) ([]*userv1.Profile, error) {
	ids := make([]uuid.UUID, 0, len(items))
	for i := range items {
		if items[i].DeletedAt == nil {
			ids = append(ids, items[i].UserID)
		}
	}
	var online map[uuid.UUID]bool
	if len(ids) > 0 && s.presence != nil {
		var err error
		online, err = s.presence.Online(ctx, ids)
		if err != nil {
			online = nil
		}
	}
	out := make([]*userv1.Profile, len(items))
	for i := range items {
		p := &items[i]
		if p.DeletedAt != nil {
			out[i] = &userv1.Profile{
				UserId:      p.UserID.String(),
				Username:    p.Username,
				DisplayName: p.DisplayName,
				IsDeleted:   true,
				CreatedAt:   ts(p.CreatedAt),
				UpdatedAt:   ts(p.UpdatedAt),
			}
			continue
		}
		out[i] = &userv1.Profile{
			UserId:       p.UserID.String(),
			Username:     p.Username,
			DisplayName:  p.DisplayName,
			Bio:          p.Bio,
			AvatarUrl:    p.AvatarURL,
			LastSeenAt:   ts(p.LastSeenAt),
			Online:       online[p.UserID],
			CreatedAt:    ts(p.CreatedAt),
			UpdatedAt:    ts(p.UpdatedAt),
			Status:       statusToProto(p.Status),
			AvatarShape:  avatarShapeToProto(p.AvatarShape),
			ProfileCover: profileCoverToProto(p.ProfileCover),
		}
	}
	return out, nil
}

func (s *Server) AdminGetProfiles(ctx context.Context, req *userv1.AdminGetProfilesRequest) (*userv1.AdminGetProfilesResponse, error) {
	if len(req.GetUserIds()) > 500 {
		return nil, apperror.ErrIncorrectData
	}
	ids := make([]uuid.UUID, 0, len(req.GetUserIds()))
	for _, raw := range req.GetUserIds() {
		id, err := parseID(raw)
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	items, err := s.profiles.FindByIDsIncludeDeleted(ctx, ids)
	if err != nil {
		return nil, err
	}
	out, err := s.adminProfilesToProto(ctx, items)
	if err != nil {
		return nil, err
	}
	return &userv1.AdminGetProfilesResponse{Profiles: out}, nil
}

func (s *Server) AdminSearchProfiles(ctx context.Context, req *userv1.AdminSearchProfilesRequest) (*userv1.AdminSearchProfilesResponse, error) {
	items, err := s.profiles.AdminSearch(ctx, req.GetQuery(), clamp(req.GetLimit(), 50, 200), int(req.GetOffset()))
	if err != nil {
		return nil, err
	}
	out, err := s.adminProfilesToProto(ctx, items)
	if err != nil {
		return nil, err
	}
	return &userv1.AdminSearchProfilesResponse{Profiles: out}, nil
}

func (s *Server) AdminModerateProfile(ctx context.Context, req *userv1.AdminModerateProfileRequest) (*userv1.AdminModerateProfileResponse, error) {
	uid, err := parseID(req.GetUserId())
	if err != nil {
		return nil, err
	}
	removed, err := s.profiles.AdminModerateProfile(
		ctx, uid,
		req.GetClearAvatar(),
		req.GetClearStatus(),
		req.GetClearCover(),
		req.GetClearAvatarShape(),
		req.GetClearBio(),
	)
	if err != nil {
		return nil, err
	}
	p, err := s.profiles.FindByIDIncludeDeleted(ctx, uid)
	if err != nil {
		return nil, err
	}
	protos, err := s.adminProfilesToProto(ctx, []models.Profile{*p})
	if err != nil {
		return nil, err
	}
	var prof *userv1.Profile
	if len(protos) > 0 {
		prof = protos[0]
	}
	return &userv1.AdminModerateProfileResponse{
		RemovedAvatarUrls: removed,
		Profile:           prof,
	}, nil
}

func (s *Server) AdminGetAvatarStats(ctx context.Context, _ *userv1.AdminGetAvatarStatsRequest) (*userv1.AdminGetAvatarStatsResponse, error) {
	total, users, err := s.profiles.AdminGetAvatarStats(ctx)
	if err != nil {
		return nil, err
	}
	return &userv1.AdminGetAvatarStatsResponse{
		TotalAvatars:    total,
		UsersWithAvatar: users,
	}, nil
}

func (s *Server) ListAvatarCleanupJobs(ctx context.Context, _ *userv1.ListAvatarCleanupJobsRequest) (*userv1.ListAvatarCleanupJobsResponse, error) {
	keys, err := s.profiles.ListAvatarCleanupJobs(ctx)
	if err != nil {
		return nil, err
	}
	return &userv1.ListAvatarCleanupJobsResponse{ObjectKeys: keys}, nil
}

func (s *Server) FinishAvatarCleanupJob(ctx context.Context, req *userv1.FinishAvatarCleanupJobRequest) (*userv1.FinishAvatarCleanupJobResponse, error) {
	if err := s.profiles.FinishAvatarCleanupJob(ctx, req.GetObjectKey(), req.GetSucceeded()); err != nil {
		return nil, err
	}
	return &userv1.FinishAvatarCleanupJobResponse{}, nil
}
