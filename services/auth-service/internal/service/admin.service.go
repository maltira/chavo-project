package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"

	"github.com/maltira/chavo-project-backend/services/auth-service/internal/apperror"
	"github.com/maltira/chavo-project-backend/services/auth-service/internal/events"
	"github.com/maltira/chavo-project-backend/services/auth-service/internal/models"
	"github.com/maltira/chavo-project-backend/services/auth-service/internal/repository"
)

type AdminService interface {
	GetUserRole(ctx context.Context, userID uuid.UUID) (*models.User, error)
	GetStats(ctx context.Context, days int) (*models.AuthStats, error)
	ListUsers(ctx context.Context, f repository.AdminListUsersFilter) ([]models.AdminAuthUser, int64, error)
	GetUser(ctx context.Context, userID uuid.UUID) (*models.AdminAuthUser, []models.RefreshToken, error)
	BanUser(ctx context.Context, userID, actorID uuid.UUID, reason string, durationSeconds int64, ip string) (*models.AdminAuthUser, error)
	UnbanUser(ctx context.Context, userID, actorID uuid.UUID, reason, ip string) (*models.AdminAuthUser, error)
	RevokeUserSessions(ctx context.Context, userID, actorID uuid.UUID, reason, ip string) (int32, error)
	ResetUserTOTP(ctx context.Context, userID, actorID uuid.UUID, reason, ip string) error
	SetUserRole(ctx context.Context, userID, actorID uuid.UUID, role, reason, ip string) (*models.AdminAuthUser, error)
	RecordAuditLog(ctx context.Context, entry *models.AuditLogEntry) (int64, error)
	ListAuditLogs(ctx context.Context, f repository.AdminAuditFilter) ([]models.AuditLogEntry, int64, error)
}

type adminService struct {
	userRepo     repository.UserRepository
	adminRepo    repository.AdminRepository
	tokenRepo    repository.TokenRepository
	backupRepo   repository.BackupCodeRepository
	outboxRepo   repository.OutboxRepository
	pool         *pgxpool.Pool
	rdb          *redis.Client
	notifyOutbox func()
	log          *zap.Logger
}

func NewAdminService(
	userRepo repository.UserRepository,
	adminRepo repository.AdminRepository,
	tokenRepo repository.TokenRepository,
	backupRepo repository.BackupCodeRepository,
	outboxRepo repository.OutboxRepository,
	pool *pgxpool.Pool,
	rdb *redis.Client,
	notifyOutbox func(),
	log *zap.Logger,
) AdminService {
	return &adminService{
		userRepo:     userRepo,
		adminRepo:    adminRepo,
		tokenRepo:    tokenRepo,
		backupRepo:   backupRepo,
		outboxRepo:   outboxRepo,
		pool:         pool,
		rdb:          rdb,
		notifyOutbox: notifyOutbox,
		log:          log,
	}
}

func (s *adminService) GetUserRole(ctx context.Context, userID uuid.UUID) (*models.User, error) {
	return s.userRepo.FindByID(ctx, userID)
}

func (s *adminService) GetStats(ctx context.Context, days int) (*models.AuthStats, error) {
	return s.adminRepo.GetStats(ctx, days)
}

func (s *adminService) ListUsers(ctx context.Context, f repository.AdminListUsersFilter) ([]models.AdminAuthUser, int64, error) {
	return s.adminRepo.ListUsers(ctx, f)
}

func (s *adminService) GetUser(ctx context.Context, userID uuid.UUID) (*models.AdminAuthUser, []models.RefreshToken, error) {
	user, err := s.adminRepo.FindUserByIDAny(ctx, userID)
	if err != nil {
		return nil, nil, err
	}
	sessions, err := s.tokenRepo.ListActiveByUser(ctx, userID)
	if err != nil {
		return nil, nil, fmt.Errorf("list admin user sessions: %w", err)
	}
	return user, sessions, nil
}

func (s *adminService) authorizeUserAction(ctx context.Context, actorID, targetID uuid.UUID) (*models.User, *models.User, error) {
	if actorID == targetID {
		return nil, nil, apperror.ErrCannotModifySelf
	}
	actor, err := s.userRepo.FindByID(ctx, actorID)
	if err != nil {
		return nil, nil, err
	}
	if !actor.EmailVerified || !models.IsAdminRole(actor.Role) || actor.IsBanned(time.Now()) {
		return nil, nil, apperror.ErrForbidden
	}
	target, err := s.userRepo.FindByID(ctx, targetID)
	if err != nil {
		return nil, nil, err
	}
	if models.IsAdminRole(target.Role) && actor.Role != models.RoleSuperAdmin {
		return nil, nil, apperror.ErrSuperAdminRequired
	}
	return actor, target, nil
}

func (s *adminService) lockRoleMutation(ctx context.Context, tx pgx.Tx, actorID, targetID uuid.UUID, requireSuperAdmin bool) (string, error) {
	// проверка последнего суперадмина должна видеть все завершённые изменения ролей и банов
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, repository.AdminRoleMutationLock); err != nil {
		return "", err
	}
	var actorRole, targetRole string
	var actorActive bool
	if err := tx.QueryRow(ctx, `SELECT role, email_verified AND
		(banned_at IS NULL OR (banned_until IS NOT NULL AND banned_until <= NOW()))
		FROM users WHERE id = $1 AND deleted_at IS NULL FOR SHARE`, actorID).Scan(&actorRole, &actorActive); err != nil {
		return "", err
	}
	if !actorActive || !models.IsAdminRole(actorRole) {
		return "", apperror.ErrForbidden
	}
	if err := tx.QueryRow(ctx, `SELECT role FROM users WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`, targetID).Scan(&targetRole); err != nil {
		return "", err
	}
	if (requireSuperAdmin || models.IsAdminRole(targetRole)) && actorRole != models.RoleSuperAdmin {
		return "", apperror.ErrSuperAdminRequired
	}
	return targetRole, nil
}

func (s *adminService) BanUser(ctx context.Context, userID, actorID uuid.UUID, reason string, durationSeconds int64, ip string) (*models.AdminAuthUser, error) {
	if userID == actorID {
		return nil, apperror.ErrCannotModifySelf
	}
	if durationSeconds < 0 || durationSeconds > 365*24*3600 {
		return nil, apperror.ErrIncorrectData
	}

	if _, _, err := s.authorizeUserAction(ctx, actorID, userID); err != nil {
		return nil, err
	}

	var until *time.Time
	if durationSeconds > 0 {
		t := time.Now().Add(time.Duration(durationSeconds) * time.Second)
		until = &t
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin ban tx: %w", err)
	}
	defer tx.Rollback(ctx)

	targetRole, err := s.lockRoleMutation(ctx, tx, actorID, userID, false)
	if err != nil {
		return nil, err
	}
	if targetRole == models.RoleSuperAdmin {
		cnt, err := s.adminRepo.CountActiveSuperAdminsTx(ctx, tx)
		if err != nil {
			return nil, err
		}
		if cnt <= 1 {
			return nil, apperror.ErrLastSuperAdmin
		}
	}

	updated, err := s.adminRepo.BanTx(ctx, tx, userID, actorID, reason, until)
	if err != nil {
		return nil, err
	}

	revokedIDs, err := s.tokenRepo.RevokeAllByUserTx(ctx, tx, userID, nil)
	if err != nil {
		return nil, fmt.Errorf("revoke tokens on ban: %w", err)
	}
	if s.outboxRepo != nil {
		for _, sid := range revokedIDs {
			ev := events.NewEvent(events.TypeSessionRevoked, events.SessionRevokedPayload{
				SessionID: sid,
				UserID:    userID,
				Reason:    "banned",
			})
			if err = s.outboxRepo.InsertTx(ctx, tx, events.TopicAuthEvents, userID.String(), ev); err != nil {
				return nil, fmt.Errorf("enqueue session.revoked on ban: %w", err)
			}
		}
	}

	details := mustJSON(map[string]any{
		"duration_seconds": durationSeconds,
		"banned_until":     until,
		"revoked_sessions": len(revokedIDs),
	})
	if _, err = s.adminRepo.InsertAuditLogTx(ctx, tx, &models.AuditLogEntry{
		ActorID:     actorID,
		Action:      "user.ban",
		TargetType:  "user",
		TargetID:    userID.String(),
		Reason:      strPtr(reason),
		DetailsJSON: details,
		IPAddress:   strPtr(ip),
	}); err != nil {
		return nil, err
	}

	if err = tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit ban tx: %w", err)
	}

	if s.notifyOutbox != nil && len(revokedIDs) > 0 {
		s.notifyOutbox()
	}
	if err = deleteRedisKeys(ctx, s.rdb, s.log, sessionRedisKeys(revokedIDs...)...); err != nil {
		s.log.Warn("Failed to delete banned user sessions from Redis", zap.String("user_id", userID.String()), zap.Error(err))
	}

	return &models.AdminAuthUser{User: *updated, ActiveSessions: 0}, nil
}

func (s *adminService) UnbanUser(ctx context.Context, userID, actorID uuid.UUID, reason, ip string) (*models.AdminAuthUser, error) {
	if _, _, err := s.authorizeUserAction(ctx, actorID, userID); err != nil {
		return nil, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin unban tx: %w", err)
	}
	defer tx.Rollback(ctx)

	if _, err := s.lockRoleMutation(ctx, tx, actorID, userID, false); err != nil {
		return nil, err
	}
	updated, err := s.adminRepo.UnbanTx(ctx, tx, userID)
	if err != nil {
		return nil, err
	}
	if _, err = s.adminRepo.InsertAuditLogTx(ctx, tx, &models.AuditLogEntry{
		ActorID:    actorID,
		Action:     "user.unban",
		TargetType: "user",
		TargetID:   userID.String(),
		Reason:     strPtr(reason),
		IPAddress:  strPtr(ip),
	}); err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit unban tx: %w", err)
	}
	return &models.AdminAuthUser{User: *updated, ActiveSessions: 0}, nil
}

func (s *adminService) RevokeUserSessions(ctx context.Context, userID, actorID uuid.UUID, reason, ip string) (int32, error) {
	if _, _, err := s.authorizeUserAction(ctx, actorID, userID); err != nil {
		return 0, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("begin revoke sessions tx: %w", err)
	}
	defer tx.Rollback(ctx)

	revokedIDs, err := s.tokenRepo.RevokeAllByUserTx(ctx, tx, userID, nil)
	if err != nil {
		return 0, fmt.Errorf("revoke all user sessions: %w", err)
	}
	if s.outboxRepo != nil {
		for _, sid := range revokedIDs {
			ev := events.NewEvent(events.TypeSessionRevoked, events.SessionRevokedPayload{
				SessionID: sid,
				UserID:    userID,
				Reason:    "admin_revoked",
			})
			if err = s.outboxRepo.InsertTx(ctx, tx, events.TopicAuthEvents, userID.String(), ev); err != nil {
				return 0, fmt.Errorf("enqueue session.revoked: %w", err)
			}
		}
	}
	details := mustJSON(map[string]any{"revoked_sessions": len(revokedIDs)})
	if _, err = s.adminRepo.InsertAuditLogTx(ctx, tx, &models.AuditLogEntry{
		ActorID:     actorID,
		Action:      "user.sessions_revoke",
		TargetType:  "user",
		TargetID:    userID.String(),
		Reason:      strPtr(reason),
		DetailsJSON: details,
		IPAddress:   strPtr(ip),
	}); err != nil {
		return 0, err
	}
	if err = tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit revoke sessions tx: %w", err)
	}

	if s.notifyOutbox != nil && len(revokedIDs) > 0 {
		s.notifyOutbox()
	}
	if err = deleteRedisKeys(ctx, s.rdb, s.log, sessionRedisKeys(revokedIDs...)...); err != nil {
		s.log.Warn("Failed to delete revoked sessions from Redis", zap.String("user_id", userID.String()), zap.Error(err))
	}
	return int32(len(revokedIDs)), nil
}

func (s *adminService) ResetUserTOTP(ctx context.Context, userID, actorID uuid.UUID, reason, ip string) error {
	_, user, err := s.authorizeUserAction(ctx, actorID, userID)
	if err != nil {
		return err
	}
	if user.TwoFactorMethod != models.TwoFactorTOTP {
		return apperror.ErrTOTPNotEnabled
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin reset totp tx: %w", err)
	}
	defer tx.Rollback(ctx)

	if err = s.userRepo.SwitchToEmail2FATx(ctx, tx, userID); err != nil {
		return err
	}
	if err = s.backupRepo.DeleteByUserIDTx(ctx, tx, userID); err != nil {
		return fmt.Errorf("delete backup codes on totp reset: %w", err)
	}
	if _, err = s.adminRepo.InsertAuditLogTx(ctx, tx, &models.AuditLogEntry{
		ActorID:    actorID,
		Action:     "user.totp_reset",
		TargetType: "user",
		TargetID:   userID.String(),
		Reason:     strPtr(reason),
		IPAddress:  strPtr(ip),
	}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *adminService) SetUserRole(ctx context.Context, userID, actorID uuid.UUID, role, reason, ip string) (*models.AdminAuthUser, error) {
	if !models.ValidRole(role) {
		return nil, apperror.ErrIncorrectData
	}
	if userID == actorID {
		return nil, apperror.ErrCannotModifySelf
	}
	actor, _, err := s.authorizeUserAction(ctx, actorID, userID)
	if err != nil {
		return nil, err
	}
	if actor.Role != models.RoleSuperAdmin {
		return nil, apperror.ErrSuperAdminRequired
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin set role tx: %w", err)
	}
	defer tx.Rollback(ctx)

	targetRole, err := s.lockRoleMutation(ctx, tx, actorID, userID, true)
	if err != nil {
		return nil, err
	}
	if targetRole == models.RoleSuperAdmin && role != models.RoleSuperAdmin {
		cnt, err := s.adminRepo.CountActiveSuperAdminsTx(ctx, tx)
		if err != nil {
			return nil, err
		}
		if cnt <= 1 {
			return nil, apperror.ErrLastSuperAdmin
		}
	}

	updated, err := s.adminRepo.SetRoleTx(ctx, tx, userID, role)
	if err != nil {
		return nil, err
	}
	details := mustJSON(map[string]any{
		"old_role": targetRole,
		"new_role": role,
	})
	if _, err = s.adminRepo.InsertAuditLogTx(ctx, tx, &models.AuditLogEntry{
		ActorID:     actorID,
		Action:      "user.role_change",
		TargetType:  "user",
		TargetID:    userID.String(),
		Reason:      strPtr(reason),
		DetailsJSON: details,
		IPAddress:   strPtr(ip),
	}); err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit set role tx: %w", err)
	}
	full, err := s.adminRepo.FindUserByIDAny(ctx, updated.ID)
	if err != nil {
		return &models.AdminAuthUser{User: *updated}, nil
	}
	return full, nil
}

func (s *adminService) RecordAuditLog(ctx context.Context, entry *models.AuditLogEntry) (int64, error) {
	if entry == nil || entry.ActorID == uuid.Nil || strings.TrimSpace(entry.Action) == "" || strings.TrimSpace(entry.TargetType) == "" {
		return 0, apperror.ErrIncorrectData
	}
	return s.adminRepo.InsertAuditLog(ctx, entry)
}

func (s *adminService) ListAuditLogs(ctx context.Context, f repository.AdminAuditFilter) ([]models.AuditLogEntry, int64, error) {
	return s.adminRepo.ListAuditLogs(ctx, f)
}

func strPtr(s string) *string {
	t := strings.TrimSpace(s)
	if t == "" {
		return nil
	}
	return &t
}

func mustJSON(v any) *string {
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	s := string(b)
	return &s
}
