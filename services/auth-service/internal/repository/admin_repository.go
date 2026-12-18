package repository

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/maltira/chavo-project-backend/services/auth-service/internal/apperror"
	"github.com/maltira/chavo-project-backend/services/auth-service/internal/models"
)

type AdminListUsersFilter struct {
	Query             string
	Filter            string // all, active, banned, deleted, totp, admins
	UserIDs           []uuid.UUID
	RestrictToUserIDs bool
	Limit             int
	Offset            int
}

type AdminAuditFilter struct {
	Action     string
	TargetType string
	ActorID    *uuid.UUID
	Query      string
	Limit      int
	Offset     int
}

type AdminRepository interface {
	GetStats(ctx context.Context, days int) (*models.AuthStats, error)
	FindUserByIDAny(ctx context.Context, id uuid.UUID) (*models.AdminAuthUser, error)
	ListUsers(ctx context.Context, f AdminListUsersFilter) ([]models.AdminAuthUser, int64, error)
	BanTx(ctx context.Context, tx pgx.Tx, userID, actorID uuid.UUID, reason string, until *time.Time) (*models.User, error)
	UnbanTx(ctx context.Context, tx pgx.Tx, userID uuid.UUID) (*models.User, error)
	SetRoleTx(ctx context.Context, tx pgx.Tx, userID uuid.UUID, role string) (*models.User, error)
	CountActiveSuperAdminsTx(ctx context.Context, tx pgx.Tx) (int64, error)
	InsertAuditLog(ctx context.Context, entry *models.AuditLogEntry) (int64, error)
	InsertAuditLogTx(ctx context.Context, tx pgx.Tx, entry *models.AuditLogEntry) (int64, error)
	ListAuditLogs(ctx context.Context, f AdminAuditFilter) ([]models.AuditLogEntry, int64, error)
}

type adminRepository struct {
	pool *pgxpool.Pool
}

func NewAdminRepository(pool *pgxpool.Pool) AdminRepository {
	return &adminRepository{pool: pool}
}

func (r *adminRepository) GetStats(ctx context.Context, days int) (*models.AuthStats, error) {
	if days <= 0 || days > 90 {
		days = 30
	}
	var st models.AuthStats
	err := r.pool.QueryRow(ctx, `
		SELECT
			COUNT(*) FILTER (WHERE deleted_at IS NULL) AS total_users,
			COUNT(*) FILTER (WHERE deleted_at IS NULL AND email_verified = TRUE) AS verified_users,
			COUNT(*) FILTER (WHERE deleted_at IS NULL AND banned_at IS NOT NULL AND (banned_until IS NULL OR banned_until > NOW())) AS banned_users,
			COUNT(*) FILTER (WHERE deleted_at IS NOT NULL) AS deleted_users,
			COUNT(*) FILTER (WHERE deleted_at IS NULL AND two_factor_method = 'totp') AS totp_users,
			COUNT(*) FILTER (WHERE deleted_at IS NULL AND role IN ('admin', 'superadmin')) AS admin_users,
			COUNT(*) FILTER (WHERE deleted_at IS NULL AND created_at >= NOW() - INTERVAL '24 hours') AS new_users_24h,
			COUNT(*) FILTER (WHERE deleted_at IS NULL AND created_at >= NOW() - INTERVAL '7 days') AS new_users_7d
		FROM users
	`).Scan(
		&st.TotalUsers, &st.VerifiedUsers, &st.BannedUsers, &st.DeletedUsers,
		&st.TOTPUsers, &st.AdminUsers, &st.NewUsers24h, &st.NewUsers7d,
	)
	if err != nil {
		return nil, fmt.Errorf("auth user stats: %w", err)
	}

	if err = r.pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM refresh_tokens WHERE revoked_at IS NULL AND expires_at > NOW()`,
	).Scan(&st.ActiveSessions); err != nil {
		return nil, fmt.Errorf("auth session stats: %w", err)
	}

	if err = r.pool.QueryRow(ctx, `
		SELECT
			COUNT(*) FILTER (WHERE published_at IS NULL AND failed_at IS NULL),
			COUNT(*) FILTER (WHERE failed_at IS NOT NULL)
		FROM outbox_events
	`).Scan(&st.PendingOutbox, &st.FailedOutbox); err != nil {
		return nil, fmt.Errorf("auth outbox stats: %w", err)
	}

	rows, err := r.pool.Query(ctx, `
		SELECT to_char(d::date, 'YYYY-MM-DD') AS day, COALESCE(c.cnt, 0)
		FROM generate_series(
			date_trunc('day', NOW() AT TIME ZONE 'UTC') - (($1 - 1) * INTERVAL '1 day'),
			date_trunc('day', NOW() AT TIME ZONE 'UTC'),
			INTERVAL '1 day'
		) AS d
		LEFT JOIN (
			SELECT date_trunc('day', created_at AT TIME ZONE 'UTC') AS day, COUNT(*) AS cnt
			FROM users
			WHERE created_at >= date_trunc('day', NOW() AT TIME ZONE 'UTC') - (($1 - 1) * INTERVAL '1 day')
			GROUP BY 1
		) c ON c.day = d
		ORDER BY d ASC
	`, days)
	if err != nil {
		return nil, fmt.Errorf("auth daily registrations: %w", err)
	}
	defer rows.Close()

	st.RegistrationsByDay = make([]models.DailyCount, 0, days)
	for rows.Next() {
		var dc models.DailyCount
		if err = rows.Scan(&dc.Date, &dc.Count); err != nil {
			return nil, fmt.Errorf("scan daily registration: %w", err)
		}
		st.RegistrationsByDay = append(st.RegistrationsByDay, dc)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return &st, nil
}

const adminUserSelect = `
	SELECT u.id, u.email, u.password_hash, u.email_verified,
	       u.two_factor_method, u.totp_secret_enc, u.totp_verified_at,
	       u.role, u.banned_at, u.banned_until, u.ban_reason, u.banned_by,
	       u.created_at, u.updated_at, u.deleted_at,
	       COALESCE((
	           SELECT COUNT(*)::int FROM refresh_tokens rt
	           WHERE rt.user_id = u.id AND rt.revoked_at IS NULL AND rt.expires_at > NOW()
	       ), 0) AS active_sessions
	FROM users u
`

func (r *adminRepository) FindUserByIDAny(ctx context.Context, id uuid.UUID) (*models.AdminAuthUser, error) {
	var u models.AdminAuthUser
	err := r.pool.QueryRow(ctx, adminUserSelect+` WHERE u.id = $1`, id).Scan(
		&u.ID, &u.Email, &u.PasswordHash, &u.EmailVerified,
		&u.TwoFactorMethod, &u.TOTPSecretEnc, &u.TOTPVerifiedAt,
		&u.Role, &u.BannedAt, &u.BannedUntil, &u.BanReason, &u.BannedBy,
		&u.CreatedAt, &u.UpdatedAt, &u.DeletedAt, &u.ActiveSessions,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, apperror.ErrNotFound
		}
		return nil, err
	}
	return &u, nil
}

func (r *adminRepository) ListUsers(ctx context.Context, f AdminListUsersFilter) ([]models.AdminAuthUser, int64, error) {
	if f.RestrictToUserIDs && len(f.UserIDs) == 0 {
		return nil, 0, nil
	}
	limit := f.Limit
	if limit <= 0 || limit > 100 {
		limit = 25
	}
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}

	var conds []string
	var args []any
	addArg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}

	switch f.Filter {
	case "active":
		conds = append(conds, `u.deleted_at IS NULL AND (u.banned_at IS NULL OR (u.banned_until IS NOT NULL AND u.banned_until <= NOW()))`)
	case "banned":
		conds = append(conds, `u.deleted_at IS NULL AND u.banned_at IS NOT NULL AND (u.banned_until IS NULL OR u.banned_until > NOW())`)
	case "deleted":
		conds = append(conds, `u.deleted_at IS NOT NULL`)
	case "email":
		conds = append(conds, `u.deleted_at IS NULL AND u.two_factor_method = 'email'`)
	case "totp":
		conds = append(conds, `u.deleted_at IS NULL AND u.two_factor_method = 'totp'`)
	case "admins":
		conds = append(conds, `u.deleted_at IS NULL AND u.role IN ('admin', 'superadmin')`)
	}

	q := strings.TrimSpace(f.Query)
	if f.RestrictToUserIDs {
		p := addArg(f.UserIDs)
		conds = append(conds, fmt.Sprintf(`u.id = ANY(%s)`, p))
	}

	if q != "" {
		var searchOr []string
		pLike := addArg("%" + escapeLike(q) + "%")
		searchOr = append(searchOr, fmt.Sprintf(`u.email ILIKE %s ESCAPE '\'`, pLike))
		if parsed, err := uuid.Parse(q); err == nil {
			pID := addArg(parsed)
			searchOr = append(searchOr, fmt.Sprintf(`u.id = %s`, pID))
		}
		if !f.RestrictToUserIDs && len(f.UserIDs) > 0 {
			pIDs := addArg(f.UserIDs)
			searchOr = append(searchOr, fmt.Sprintf(`u.id = ANY(%s)`, pIDs))
		}
		conds = append(conds, "("+strings.Join(searchOr, " OR ")+")")
	}

	where := ""
	if len(conds) > 0 {
		where = " WHERE " + strings.Join(conds, " AND ")
	}

	var total int64
	if err := r.pool.QueryRow(ctx, `SELECT COUNT(*) FROM users u`+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count admin users: %w", err)
	}
	if total == 0 {
		return nil, 0, nil
	}

	pLimit := addArg(limit)
	pOffset := addArg(offset)
	rows, err := r.pool.Query(ctx,
		adminUserSelect+where+fmt.Sprintf(` ORDER BY u.created_at DESC, u.id DESC LIMIT %s OFFSET %s`, pLimit, pOffset),
		args...,
	)
	if err != nil {
		return nil, 0, fmt.Errorf("list admin users: %w", err)
	}
	defer rows.Close()

	res := make([]models.AdminAuthUser, 0, limit)
	for rows.Next() {
		var u models.AdminAuthUser
		if err = rows.Scan(
			&u.ID, &u.Email, &u.PasswordHash, &u.EmailVerified,
			&u.TwoFactorMethod, &u.TOTPSecretEnc, &u.TOTPVerifiedAt,
			&u.Role, &u.BannedAt, &u.BannedUntil, &u.BanReason, &u.BannedBy,
			&u.CreatedAt, &u.UpdatedAt, &u.DeletedAt, &u.ActiveSessions,
		); err != nil {
			return nil, 0, fmt.Errorf("scan admin user: %w", err)
		}
		res = append(res, u)
	}
	return res, total, rows.Err()
}

func (r *adminRepository) BanTx(ctx context.Context, tx pgx.Tx, userID, actorID uuid.UUID, reason string, until *time.Time) (*models.User, error) {
	var reasonPtr *string
	if trimmed := strings.TrimSpace(reason); trimmed != "" {
		reasonPtr = &trimmed
	}
	var u models.User
	err := tx.QueryRow(ctx,
		`UPDATE users
		 SET banned_at = NOW(), banned_until = $2, ban_reason = $3, banned_by = $4, updated_at = NOW()
		 WHERE id = $1 AND deleted_at IS NULL
		 RETURNING `+userColumns,
		userID, until, reasonPtr, actorID,
	).Scan(
		&u.ID, &u.Email, &u.PasswordHash, &u.EmailVerified,
		&u.TwoFactorMethod, &u.TOTPSecretEnc, &u.TOTPVerifiedAt,
		&u.Role, &u.BannedAt, &u.BannedUntil, &u.BanReason, &u.BannedBy,
		&u.CreatedAt, &u.UpdatedAt, &u.DeletedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, apperror.ErrNotFound
		}
		return nil, err
	}
	return &u, nil
}

func (r *adminRepository) UnbanTx(ctx context.Context, tx pgx.Tx, userID uuid.UUID) (*models.User, error) {
	var u models.User
	err := tx.QueryRow(ctx,
		`UPDATE users
		 SET banned_at = NULL, banned_until = NULL, ban_reason = NULL, banned_by = NULL, updated_at = NOW()
		 WHERE id = $1 AND deleted_at IS NULL
		 RETURNING `+userColumns,
		userID,
	).Scan(
		&u.ID, &u.Email, &u.PasswordHash, &u.EmailVerified,
		&u.TwoFactorMethod, &u.TOTPSecretEnc, &u.TOTPVerifiedAt,
		&u.Role, &u.BannedAt, &u.BannedUntil, &u.BanReason, &u.BannedBy,
		&u.CreatedAt, &u.UpdatedAt, &u.DeletedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, apperror.ErrNotFound
		}
		return nil, err
	}
	return &u, nil
}

func (r *adminRepository) SetRoleTx(ctx context.Context, tx pgx.Tx, userID uuid.UUID, role string) (*models.User, error) {
	var u models.User
	err := tx.QueryRow(ctx,
		`UPDATE users
		 SET role = $2, updated_at = NOW()
		 WHERE id = $1 AND deleted_at IS NULL
		 RETURNING `+userColumns,
		userID, role,
	).Scan(
		&u.ID, &u.Email, &u.PasswordHash, &u.EmailVerified,
		&u.TwoFactorMethod, &u.TOTPSecretEnc, &u.TOTPVerifiedAt,
		&u.Role, &u.BannedAt, &u.BannedUntil, &u.BanReason, &u.BannedBy,
		&u.CreatedAt, &u.UpdatedAt, &u.DeletedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, apperror.ErrNotFound
		}
		return nil, err
	}
	return &u, nil
}

func (r *adminRepository) CountActiveSuperAdminsTx(ctx context.Context, tx pgx.Tx) (int64, error) {
	var count int64
	err := tx.QueryRow(ctx,
		`SELECT COUNT(*) FROM users
		 WHERE deleted_at IS NULL AND role = 'superadmin'
		   AND (banned_at IS NULL OR (banned_until IS NOT NULL AND banned_until <= NOW()))`,
	).Scan(&count)
	return count, err
}

func (r *adminRepository) InsertAuditLog(ctx context.Context, entry *models.AuditLogEntry) (int64, error) {
	return insertAudit(ctx, r.pool, entry)
}

func (r *adminRepository) InsertAuditLogTx(ctx context.Context, tx pgx.Tx, entry *models.AuditLogEntry) (int64, error) {
	return insertAudit(ctx, tx, entry)
}

type queryRowExecer interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func insertAudit(ctx context.Context, db queryRowExecer, entry *models.AuditLogEntry) (int64, error) {
	var id int64
	var ipPtr *string
	if entry.IPAddress != nil && strings.TrimSpace(*entry.IPAddress) != "" {
		ip := strings.TrimSpace(*entry.IPAddress)
		ipPtr = &ip
	}
	err := db.QueryRow(ctx,
		`INSERT INTO admin_audit_logs (actor_id, action, target_type, target_id, reason, details, ip_address)
		 VALUES ($1, $2, $3, $4, $5, $6::jsonb, $7::inet)
		 RETURNING id`,
		entry.ActorID, entry.Action, entry.TargetType, entry.TargetID, entry.Reason, entry.DetailsJSON, ipPtr,
	).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("insert audit log: %w", err)
	}
	return id, nil
}

func (r *adminRepository) ListAuditLogs(ctx context.Context, f AdminAuditFilter) ([]models.AuditLogEntry, int64, error) {
	limit := f.Limit
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}

	var conds []string
	var args []any
	addArg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}

	if a := strings.TrimSpace(f.Action); a != "" {
		p := addArg(a)
		conds = append(conds, fmt.Sprintf(`action = %s`, p))
	}
	if t := strings.TrimSpace(f.TargetType); t != "" {
		p := addArg(t)
		conds = append(conds, fmt.Sprintf(`target_type = %s`, p))
	}
	if f.ActorID != nil && *f.ActorID != uuid.Nil {
		p := addArg(*f.ActorID)
		conds = append(conds, fmt.Sprintf(`actor_id = %s`, p))
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		p := addArg("%" + escapeLike(q) + "%")
		conds = append(conds, fmt.Sprintf(`(target_id ILIKE %s ESCAPE '\' OR COALESCE(reason, '') ILIKE %s ESCAPE '\' OR action ILIKE %s ESCAPE '\')`, p, p, p))
	}

	where := ""
	if len(conds) > 0 {
		where = " WHERE " + strings.Join(conds, " AND ")
	}

	var total int64
	if err := r.pool.QueryRow(ctx, `SELECT COUNT(*) FROM admin_audit_logs`+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count audit logs: %w", err)
	}
	if total == 0 {
		return nil, 0, nil
	}

	pLimit := addArg(limit)
	pOffset := addArg(offset)
	rows, err := r.pool.Query(ctx,
		`SELECT id, actor_id, action, target_type, target_id, reason, details::text, host(ip_address), created_at
		 FROM admin_audit_logs`+where+fmt.Sprintf(` ORDER BY created_at DESC, id DESC LIMIT %s OFFSET %s`, pLimit, pOffset),
		args...,
	)
	if err != nil {
		return nil, 0, fmt.Errorf("list audit logs: %w", err)
	}
	defer rows.Close()

	res := make([]models.AuditLogEntry, 0, limit)
	for rows.Next() {
		var e models.AuditLogEntry
		if err = rows.Scan(
			&e.ID, &e.ActorID, &e.Action, &e.TargetType, &e.TargetID,
			&e.Reason, &e.DetailsJSON, &e.IPAddress, &e.CreatedAt,
		); err != nil {
			return nil, 0, fmt.Errorf("scan audit log: %w", err)
		}
		res = append(res, e)
	}
	return res, total, rows.Err()
}

func escapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}
