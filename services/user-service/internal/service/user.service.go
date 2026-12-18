package service

import (
	"context"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/maltira/chavo-project-backend/proto/media"

	"github.com/maltira/chavo-project-backend/services/user-service/internal/apperror"
	"github.com/maltira/chavo-project-backend/services/user-service/internal/models"
	"github.com/maltira/chavo-project-backend/services/user-service/internal/repository"
)

var usernameRe = regexp.MustCompile(`^[a-zA-Z0-9_]+$`)

type CreateProfileInput struct {
	Username    string
	DisplayName string
	Bio         *string
	AvatarURL   *string
}

type ProfileService interface {
	ListAvatarCleanupJobs(ctx context.Context) ([]string, error)
	FinishAvatarCleanupJob(ctx context.Context, key string, succeeded bool) error
	Create(ctx context.Context, userID uuid.UUID, input CreateProfileInput) error
	Update(ctx context.Context, userID uuid.UUID, data map[string]string) error
	GetAllBySearch(ctx context.Context, query string, limit, offset int) ([]models.Profile, error)
	SearchByIDs(ctx context.Context, userIDs []uuid.UUID, query string, limit int) ([]models.Profile, error)
	FindByID(ctx context.Context, userID uuid.UUID) (*models.Profile, error)
	FindByIDIncludeDeleted(ctx context.Context, userID uuid.UUID) (*models.Profile, error)
	DeleteAccount(ctx context.Context, userID uuid.UUID) error
	UpdateLastSeen(ctx context.Context, userID uuid.UUID, at time.Time) error
	LastSeen(ctx context.Context, userIDs []uuid.UUID) (map[uuid.UUID]time.Time, error)
	FindByIDsIncludeDeleted(ctx context.Context, userIDs []uuid.UUID) ([]models.Profile, error)
	AdminSearch(ctx context.Context, query string, limit, offset int) ([]models.Profile, error)
	AdminModerateProfile(ctx context.Context, userID uuid.UUID, clearAvatar, clearStatus, clearCover, clearShape, clearBio bool) ([]string, error)
	AdminGetAvatarStats(ctx context.Context) (totalAvatars, usersWithAvatar int64, err error)
}

type profileService struct {
	repo repository.ProfileRepository
}

func NewProfileService(repo repository.ProfileRepository) ProfileService {
	return &profileService{repo: repo}
}

func (s *profileService) Create(ctx context.Context, userID uuid.UUID, input CreateProfileInput) error {
	n := utf8.RuneCountInString(input.Username)
	if n < 3 || n > 32 || !usernameRe.MatchString(input.Username) {
		return apperror.ErrInvalidUsername
	}

	n = utf8.RuneCountInString(input.DisplayName)
	if n < 1 || n > 100 {
		return apperror.ErrInvalidDisplayName
	}

	if input.Bio != nil && utf8.RuneCountInString(*input.Bio) > 255 {
		return apperror.ErrInvalidBio
	}

	exists, err := s.repo.UsernameExists(ctx, input.Username)
	if err != nil {
		return err
	}
	if exists {
		return apperror.ErrUsernameExists
	}

	// аватарку ставит только Gateway после загрузки: принимается лишь выданный им путь
	var avatar *string
	if input.AvatarURL != nil {
		v, err := media.NormalizeAvatarURL(*input.AvatarURL)
		if err != nil {
			return err
		}
		avatar = v
	}

	profile := &models.Profile{
		UserID:      userID,
		Username:    input.Username,
		DisplayName: input.DisplayName,
		Bio:         input.Bio,
		AvatarURL:   avatar,
	}
	return s.repo.Create(ctx, profile, &models.Settings{UserID: userID})
}

func (s *profileService) Update(ctx context.Context, userID uuid.UUID, data map[string]string) error {
	updates := make(map[string]any)

	if v, ok := data["username"]; ok {
		n := utf8.RuneCountInString(v)
		if n < 3 || n > 32 || !usernameRe.MatchString(v) {
			return apperror.ErrInvalidUsername
		}
		exists, err := s.repo.UsernameExists(ctx, v)
		if err != nil {
			return err
		}
		if exists {
			return apperror.ErrUsernameExists
		}
		updates["username"] = v
	}

	if v, ok := data["display_name"]; ok {
		n := utf8.RuneCountInString(v)
		if n < 1 || n > 100 {
			return apperror.ErrInvalidDisplayName
		}
		updates["display_name"] = v
	}

	if v, ok := data["bio"]; ok {
		if utf8.RuneCountInString(v) > 255 {
			return apperror.ErrInvalidBio
		}
		updates["bio"] = v
	}

	// пустая строка убирает аватарку (NULL), иначе - только путь, который выдал Gateway после загрузки
	if v, ok := data["avatar_url"]; ok {
		avatar, err := media.NormalizeAvatarURL(v)
		if err != nil {
			return err
		}
		updates["avatar_url"] = avatar
	}

	if len(updates) == 0 {
		return apperror.ErrNoColumnsToUpdate
	}

	return s.repo.Update(ctx, userID, updates)
}

func (s *profileService) GetAllBySearch(ctx context.Context, query string, limit, offset int) ([]models.Profile, error) {
	cleanQuery := strings.TrimSpace(strings.TrimPrefix(query, "@"))
	if utf8.RuneCountInString(cleanQuery) < 3 {
		return []models.Profile{}, nil
	}
	return s.repo.GetAllBySearch(ctx, cleanQuery, limit, offset)
}

func (s *profileService) SearchByIDs(ctx context.Context, userIDs []uuid.UUID, query string, limit int) ([]models.Profile, error) {
	if len(userIDs) == 0 {
		return []models.Profile{}, nil
	}
	if len(userIDs) > 5000 {
		userIDs = userIDs[:5000]
	}
	if limit <= 0 {
		limit = 6
	}
	if limit > 20 {
		limit = 20
	}
	cleanQuery := strings.TrimSpace(strings.TrimPrefix(query, "@"))
	if utf8.RuneCountInString(cleanQuery) > 64 {
		runes := []rune(cleanQuery)
		cleanQuery = string(runes[:64])
	}
	return s.repo.SearchByIDs(ctx, userIDs, cleanQuery, limit)
}

func (s *profileService) FindByID(ctx context.Context, userID uuid.UUID) (*models.Profile, error) {
	return s.repo.FindByID(ctx, userID)
}

func (s *profileService) FindByIDIncludeDeleted(ctx context.Context, userID uuid.UUID) (*models.Profile, error) {
	return s.repo.FindByIDIncludeDeleted(ctx, userID)
}

func (s *profileService) DeleteAccount(ctx context.Context, userID uuid.UUID) error {
	return s.repo.DeleteAccount(ctx, userID)
}

func (s *profileService) UpdateLastSeen(ctx context.Context, userID uuid.UUID, at time.Time) error {
	return s.repo.UpdateLastSeenAt(ctx, userID, at)
}

func (s *profileService) LastSeen(ctx context.Context, userIDs []uuid.UUID) (map[uuid.UUID]time.Time, error) {
	return s.repo.LastSeenAt(ctx, userIDs)
}

func (s *profileService) FindByIDsIncludeDeleted(ctx context.Context, userIDs []uuid.UUID) ([]models.Profile, error) {
	return s.repo.FindByIDsIncludeDeleted(ctx, userIDs)
}

func (s *profileService) AdminSearch(ctx context.Context, query string, limit, offset int) ([]models.Profile, error) {
	return s.repo.AdminSearch(ctx, query, limit, offset)
}

func (s *profileService) AdminModerateProfile(ctx context.Context, userID uuid.UUID, clearAvatar, clearStatus, clearCover, clearShape, clearBio bool) ([]string, error) {
	return s.repo.AdminModerateProfile(ctx, userID, clearAvatar, clearStatus, clearCover, clearShape, clearBio)
}

func (s *profileService) AdminGetAvatarStats(ctx context.Context) (int64, int64, error) {
	return s.repo.AdminGetAvatarStats(ctx)
}

func (s *profileService) ListAvatarCleanupJobs(ctx context.Context) ([]string, error) {
	return s.repo.ListAvatarCleanupJobs(ctx)
}

func (s *profileService) FinishAvatarCleanupJob(ctx context.Context, key string, succeeded bool) error {
	return s.repo.FinishAvatarCleanupJob(ctx, key, succeeded)
}
