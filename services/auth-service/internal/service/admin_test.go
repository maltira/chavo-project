package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"golang.org/x/crypto/bcrypt"

	"github.com/maltira/chavo-project-backend/services/auth-service/config"
	"github.com/maltira/chavo-project-backend/services/auth-service/internal/apperror"
	"github.com/maltira/chavo-project-backend/services/auth-service/internal/models"
)

func TestUserIsBanned(t *testing.T) {
	now := time.Now()
	past := now.Add(-time.Hour)
	future := now.Add(time.Hour)

	if (&models.User{}).IsBanned(now) {
		t.Fatal("user without banned_at should not be banned")
	}
	if !(&models.User{BannedAt: &past}).IsBanned(now) {
		t.Fatal("user with permanent ban should be banned")
	}
	if !(&models.User{BannedAt: &past, BannedUntil: &future}).IsBanned(now) {
		t.Fatal("user with future banned_until should be banned")
	}
	if (&models.User{BannedAt: &past, BannedUntil: &past}).IsBanned(now) {
		t.Fatal("user with expired banned_until should not be banned")
	}
}

func TestAdminBanAndRoleGuards(t *testing.T) {
	adminID := uuid.New()
	otherAdminID := uuid.New()
	users := &stubUserRepo{
		users: map[uuid.UUID]*models.User{
			adminID: {
				ID:            adminID,
				Email:         "admin@example.com",
				EmailVerified: true,
				Role:          models.RoleAdmin,
			},
			otherAdminID: {
				ID:            otherAdminID,
				Email:         "boss@example.com",
				EmailVerified: true,
				Role:          models.RoleSuperAdmin,
			},
		},
	}

	svc := NewAdminService(users, nil, nil, nil, nil, nil, nil, nil, zap.NewNop())

	if _, err := svc.BanUser(context.Background(), adminID, adminID, "test", 0, ""); !errors.Is(err, apperror.ErrCannotModifySelf) {
		t.Fatalf("self ban = %v, want ErrCannotModifySelf", err)
	}
	if _, err := svc.BanUser(context.Background(), otherAdminID, adminID, "test", 0, ""); !errors.Is(err, apperror.ErrSuperAdminRequired) {
		t.Fatalf("admin banning superadmin = %v, want ErrSuperAdminRequired", err)
	}
	if _, err := svc.SetUserRole(context.Background(), otherAdminID, adminID, models.RoleUser, "test", ""); !errors.Is(err, apperror.ErrSuperAdminRequired) {
		t.Fatalf("admin changing role = %v, want ErrSuperAdminRequired", err)
	}
	if _, err := svc.SetUserRole(context.Background(), adminID, adminID, models.RoleUser, "test", ""); !errors.Is(err, apperror.ErrCannotModifySelf) {
		t.Fatalf("self role change = %v, want ErrCannotModifySelf", err)
	}
	if _, err := svc.SetUserRole(context.Background(), otherAdminID, adminID, "root", "test", ""); !errors.Is(err, apperror.ErrIncorrectData) {
		t.Fatalf("invalid role = %v, want ErrIncorrectData", err)
	}
}

func TestLoginRejectsBannedUser(t *testing.T) {
	now := time.Now()
	hash, err := bcrypt.GenerateFromPassword([]byte("Secret123!"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	uid := uuid.New()
	users := &stubUserRepo{
		users: map[uuid.UUID]*models.User{
			uid: {
				ID:            uid,
				Email:         "banned@example.com",
				PasswordHash:  string(hash),
				EmailVerified: true,
				BannedAt:      &now,
			},
		},
	}
	// FindByEmail в stubUserRepo добавим локально через обёртку
	repo := &emailStubUserRepo{stubUserRepo: users}
	authSvc := NewAuthService(repo, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, &config.Config{}, zap.NewNop())

	if _, _, err := authSvc.Login(context.Background(), "banned@example.com", "Secret123!"); !errors.Is(err, apperror.ErrAccountBanned) {
		t.Fatalf("Login banned user = %v, want ErrAccountBanned", err)
	}
}

type emailStubUserRepo struct {
	*stubUserRepo
}

func (r *emailStubUserRepo) FindByEmail(_ context.Context, email string) (*models.User, error) {
	for _, u := range r.users {
		if u.Email == email {
			return u, nil
		}
	}
	return nil, apperror.ErrNotFound
}
