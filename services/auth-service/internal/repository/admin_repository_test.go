package repository_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/maltira/chavo-project-backend/services/auth-service/internal/apperror"
	"github.com/maltira/chavo-project-backend/services/auth-service/internal/models"
	"github.com/maltira/chavo-project-backend/services/auth-service/internal/repository"
	"github.com/maltira/chavo-project-backend/services/auth-service/internal/testutil"
)

func TestAdminRepository(t *testing.T) {
	pool := testutil.Pool(t, "auth_admin_repo_test")
	users := repository.NewUserRepository(pool)
	adminRepo := repository.NewAdminRepository(pool)
	tokens := repository.NewTokenRepository(pool)
	ctx := context.Background()

	super := newUser(t, pool, "super@example.com")
	regular := newUser(t, pool, "regular@example.com")
	verify(t, pool, super.ID)
	verify(t, pool, regular.ID)

	// bootstrap superadmin через ADMIN_EMAILS и запись в аудит
	if err := users.EnsureSuperAdmins(ctx, []string{"super@example.com"}); err != nil {
		t.Fatal(err)
	}
	gotSuper, err := users.FindByID(ctx, super.ID)
	if err != nil || gotSuper.Role != models.RoleSuperAdmin {
		t.Fatalf("superadmin role = %+v, err=%v", gotSuper, err)
	}

	// создание активной сессии для regular
	if err := tokens.Save(ctx, &models.RefreshToken{
		UserID:    regular.ID,
		TokenHash: "adm-sess-1",
		ExpiresAt: time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}

	// список пользователей и фильтр
	list, total, err := adminRepo.ListUsers(ctx, repository.AdminListUsersFilter{Filter: "admins", Limit: 25})
	if err != nil || total != 1 || len(list) != 1 || list[0].ID != super.ID {
		t.Fatalf("admins filter = %+v total=%d err=%v", list, total, err)
	}
	list, total, err = adminRepo.ListUsers(ctx, repository.AdminListUsersFilter{Query: "regular", Limit: 25})
	if err != nil || total != 1 || list[0].ActiveSessions != 1 {
		t.Fatalf("query regular = %+v total=%d err=%v", list, total, err)
	}

	// бан и отзыв сессии в транзакции
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	until := time.Now().Add(time.Hour).UTC()
	banned, err := adminRepo.BanTx(ctx, tx, regular.ID, super.ID, "spam", &until)
	if err != nil || !banned.IsBanned(time.Now()) {
		t.Fatalf("ban tx = %+v err=%v", banned, err)
	}
	if _, err := adminRepo.InsertAuditLogTx(ctx, tx, &models.AuditLogEntry{
		ActorID:    super.ID,
		Action:     "user.ban",
		TargetType: "user",
		TargetID:   regular.ID.String(),
		Reason:     ptr("spam"),
		IPAddress:  ptr("127.0.0.1"),
	}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	// забаненный не может выпустить новый refresh-токен
	if err := tokens.Save(ctx, &models.RefreshToken{
		UserID:    regular.ID,
		TokenHash: "adm-sess-blocked",
		ExpiresAt: time.Now().Add(time.Hour),
	}); !errors.Is(err, apperror.ErrUnauthorized) {
		t.Fatalf("banned Save = %v, want ErrUnauthorized", err)
	}

	// статистика и журнал аудита
	stats, err := adminRepo.GetStats(ctx, 7)
	if err != nil || stats.TotalUsers != 2 || stats.BannedUsers != 1 || stats.AdminUsers != 1 || len(stats.RegistrationsByDay) != 7 {
		t.Fatalf("stats = %+v err=%v", stats, err)
	}
	logs, logTotal, err := adminRepo.ListAuditLogs(ctx, repository.AdminAuditFilter{TargetType: "user", Limit: 25})
	if err != nil || logTotal < 2 || len(logs) < 2 {
		t.Fatalf("audit logs = %+v total=%d err=%v", logs, logTotal, err)
	}

	// разбан и CLI-смена роли
	tx, err = pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	unbanned, err := adminRepo.UnbanTx(ctx, tx, regular.ID)
	if err != nil || unbanned.IsBanned(time.Now()) {
		t.Fatalf("unban tx = %+v err=%v", unbanned, err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := users.SetRoleByEmail(ctx, "super@example.com", models.RoleUser); !errors.Is(err, apperror.ErrLastSuperAdmin) {
		t.Fatalf("demote last superadmin = %v, want ErrLastSuperAdmin", err)
	}
	_ = uuid.Nil
}
