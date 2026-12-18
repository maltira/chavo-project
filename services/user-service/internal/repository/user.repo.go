package repository

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/maltira/chavo-project-backend/proto/media"
	"github.com/maltira/chavo-project-backend/services/user-service/internal/apperror"
	"github.com/maltira/chavo-project-backend/services/user-service/internal/models"
)

type ProfileRepository interface {
	ListAvatarCleanupJobs(ctx context.Context) ([]string, error)
	FinishAvatarCleanupJob(ctx context.Context, key string, succeeded bool) error
	Create(ctx context.Context, profile *models.Profile, settings *models.Settings) error
	// Update меняет перечисленные колонки; nil записывается как NULL (например, убранная аватарка)
	Update(ctx context.Context, userID uuid.UUID, updates map[string]any) error
	GetAllBySearch(ctx context.Context, query string, limit, offset int) ([]models.Profile, error)
	SearchByIDs(ctx context.Context, userIDs []uuid.UUID, query string, limit int) ([]models.Profile, error)
	FindByID(ctx context.Context, userID uuid.UUID) (*models.Profile, error)
	FindByIDIncludeDeleted(ctx context.Context, userID uuid.UUID) (*models.Profile, error)
	DeleteAccount(ctx context.Context, userID uuid.UUID) error
	UsernameExists(ctx context.Context, username string) (bool, error)
	UpdateLastSeenAt(ctx context.Context, userID uuid.UUID, lastSeen time.Time) error
	LastSeenAt(ctx context.Context, userIDs []uuid.UUID) (map[uuid.UUID]time.Time, error)
	FindByIDsIncludeDeleted(ctx context.Context, userIDs []uuid.UUID) ([]models.Profile, error)
	AdminSearch(ctx context.Context, query string, limit, offset int) ([]models.Profile, error)
	AdminModerateProfile(ctx context.Context, userID uuid.UUID, clearAvatar, clearStatus, clearCover, clearShape, clearBio bool) ([]string, error)
	AdminGetAvatarStats(ctx context.Context) (totalAvatars, usersWithAvatar int64, err error)
}

type profileRepository struct {
	pool *pgxpool.Pool
}

func NewProfileRepository(pool *pgxpool.Pool) ProfileRepository {
	return &profileRepository{pool: pool}
}

func (r *profileRepository) Create(ctx context.Context, profile *models.Profile, settings *models.Settings) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer tx.Rollback(ctx)

	_, err = tx.Exec(ctx,
		`INSERT INTO profiles (user_id, username, display_name, bio, avatar_url)
		 VALUES ($1, $2, $3, $4, $5)`,
		profile.UserID, profile.Username, profile.DisplayName, profile.Bio, profile.AvatarURL,
	)
	if err != nil {
		if isDuplicateKey(err) {
			var pgErr *pgconn.PgError
			errors.As(err, &pgErr)
			if pgErr.ConstraintName == "profiles_pkey" {
				return apperror.ErrProfileAlreadyExists
			}
			return apperror.ErrUsernameExists
		}
		return fmt.Errorf("create profile: %w", err)
	}

	_, err = tx.Exec(ctx,
		`INSERT INTO user_settings (user_id) VALUES ($1)`,
		settings.UserID,
	)
	if err != nil {
		return fmt.Errorf("create settings: %w", err)
	}

	if err = tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}
	return nil
}

var allowedProfileColumns = map[string]bool{
	"username": true, "display_name": true, "bio": true, "avatar_url": true,
}

func (r *profileRepository) Update(ctx context.Context, userID uuid.UUID, updates map[string]any) error {
	for col := range updates {
		if !allowedProfileColumns[col] {
			return fmt.Errorf("update profile: unknown column %q", col)
		}
	}

	setClauses := make([]string, 0, len(updates)+1)
	args := make([]any, 0, len(updates)+1)
	argIdx := 1

	for col, val := range updates {
		setClauses = append(setClauses, fmt.Sprintf("%s = $%d", col, argIdx))
		args = append(args, val)
		argIdx++
	}
	setClauses = append(setClauses, fmt.Sprintf("updated_at = $%d", argIdx))
	args = append(args, time.Now().UTC())
	argIdx++

	args = append(args, userID)
	query := fmt.Sprintf(
		"UPDATE profiles SET %s WHERE user_id = $%d AND deleted_at IS NULL",
		strings.Join(setClauses, ", "), argIdx,
	)

	ct, err := r.pool.Exec(ctx, query, args...)
	if err != nil {
		if isDuplicateKey(err) {
			return apperror.ErrUsernameExists
		}
		return fmt.Errorf("update profile: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return apperror.ErrNotFound
	}
	return nil
}

// profileColumns и profileJoins - общие для чтения профиля со статусом, фигурой и обложкой; истёкший статус не читается
const (
	profileColumns = `p.user_id, p.username, p.display_name, p.bio, p.avatar_url, p.last_seen_at, p.created_at, p.updated_at, p.deleted_at,
		s.icon, s.text, s.background, s.foreground, s.expires_at, sh.shape, sh.color, pc.color, pc.pattern`
	profileJoins = `LEFT JOIN user_statuses s ON s.user_id = p.user_id AND (s.expires_at IS NULL OR s.expires_at > NOW())
		LEFT JOIN user_avatar_shapes sh ON sh.user_id = p.user_id
		LEFT JOIN user_profile_covers pc ON pc.user_id = p.user_id`
)

func scanProfile(row pgx.Row) (*models.Profile, error) {
	var (
		p                          models.Profile
		stIcon, stText, stBg, stFg *string
		stExpires                  *time.Time
		shShape, shColor           *string
		pcColor, pcPattern         *string
	)
	if err := row.Scan(
		&p.UserID, &p.Username, &p.DisplayName, &p.Bio, &p.AvatarURL,
		&p.LastSeenAt, &p.CreatedAt, &p.UpdatedAt, &p.DeletedAt,
		&stIcon, &stText, &stBg, &stFg, &stExpires, &shShape, &shColor, &pcColor, &pcPattern,
	); err != nil {
		return nil, err
	}
	if stIcon != nil && stText != nil && stBg != nil && stFg != nil {
		p.Status = &models.Status{Icon: *stIcon, Text: *stText, Background: *stBg, Foreground: *stFg, ExpiresAt: stExpires}
	}
	if shShape != nil && shColor != nil {
		p.AvatarShape = &models.AvatarShape{Shape: *shShape, Color: *shColor}
	}
	if pcColor != nil && pcPattern != nil {
		p.ProfileCover = &models.ProfileCover{Color: *pcColor, Pattern: *pcPattern}
	}
	return &p, nil
}

func (r *profileRepository) GetAllBySearch(ctx context.Context, query string, limit, offset int) ([]models.Profile, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT `+profileColumns+`
		 FROM profiles p `+profileJoins+`
		 WHERE p.username ILIKE $1 AND p.deleted_at IS NULL
		 ORDER BY p.username ASC
		 LIMIT $2 OFFSET $3`,
		query+"%", limit, offset,
	)
	if err != nil {
		return nil, fmt.Errorf("search profiles: %w", err)
	}
	defer rows.Close()

	profiles := make([]models.Profile, 0)
	for rows.Next() {
		p, err := scanProfile(rows)
		if err != nil {
			return nil, fmt.Errorf("scan profile row: %w", err)
		}
		profiles = append(profiles, *p)
	}
	return profiles, nil
}

func escapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

func (r *profileRepository) SearchByIDs(ctx context.Context, userIDs []uuid.UUID, query string, limit int) ([]models.Profile, error) {
	if len(userIDs) == 0 || limit <= 0 {
		return []models.Profile{}, nil
	}
	var (
		rows pgx.Rows
		err  error
	)
	if query == "" {
		rows, err = r.pool.Query(ctx,
			`SELECT `+profileColumns+`
			 FROM profiles p `+profileJoins+`
			 WHERE p.user_id = ANY($1) AND p.deleted_at IS NULL
			 ORDER BY p.username ASC
			 LIMIT $2`,
			userIDs, limit,
		)
	} else {
		esc := escapeLike(query)
		contains := "%" + esc + "%"
		prefix := esc + "%"
		rows, err = r.pool.Query(ctx,
			`SELECT `+profileColumns+`
			 FROM profiles p `+profileJoins+`
			 WHERE p.user_id = ANY($1) AND p.deleted_at IS NULL
			   AND (p.username ILIKE $2 ESCAPE '\' OR p.display_name ILIKE $2 ESCAPE '\')
			 ORDER BY
			   CASE WHEN LOWER(p.username) = LOWER($3) THEN 0
			        WHEN p.username ILIKE $4 ESCAPE '\' THEN 1
			        WHEN p.display_name ILIKE $4 ESCAPE '\' THEN 2
			        ELSE 3 END,
			   p.username ASC
			 LIMIT $5`,
			userIDs, contains, query, prefix, limit,
		)
	}
	if err != nil {
		return nil, fmt.Errorf("search profiles by ids: %w", err)
	}
	defer rows.Close()

	profiles := make([]models.Profile, 0)
	for rows.Next() {
		p, err := scanProfile(rows)
		if err != nil {
			return nil, fmt.Errorf("scan profile row: %w", err)
		}
		profiles = append(profiles, *p)
	}
	return profiles, rows.Err()
}

func (r *profileRepository) FindByID(ctx context.Context, userID uuid.UUID) (*models.Profile, error) {
	p, err := scanProfile(r.pool.QueryRow(ctx,
		`SELECT `+profileColumns+`
		 FROM profiles p `+profileJoins+`
		 WHERE p.user_id = $1 AND p.deleted_at IS NULL`,
		userID,
	))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, apperror.ErrNotFound
		}
		return nil, fmt.Errorf("find profile by id: %w", err)
	}
	return p, nil
}

func (r *profileRepository) FindByIDIncludeDeleted(ctx context.Context, userID uuid.UUID) (*models.Profile, error) {
	p, err := scanProfile(r.pool.QueryRow(ctx,
		`SELECT `+profileColumns+`
		 FROM profiles p `+profileJoins+`
		 WHERE p.user_id = $1`,
		userID,
	))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, apperror.ErrNotFound
		}
		return nil, fmt.Errorf("find profile by id include deleted: %w", err)
	}
	return p, nil
}

// DeleteAccount помечает профиль удалённым и очищает все связанные данные; операция идемпотентна
func (r *profileRepository) DeleteAccount(ctx context.Context, userID uuid.UUID) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin delete account tx: %w", err)
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx,
		`UPDATE profiles
		 SET deleted_at = NOW(), display_name = 'Удалённый аккаунт', bio = NULL, avatar_url = NULL, updated_at = NOW()
		 WHERE user_id = $1 AND deleted_at IS NULL`,
		userID,
	); err != nil {
		return fmt.Errorf("soft delete profile: %w", err)
	}
	for _, stmt := range []struct {
		name string
		sql  string
	}{
		{"profile_avatars", `DELETE FROM profile_avatars WHERE user_id = $1`},
		{"user_statuses", `DELETE FROM user_statuses WHERE user_id = $1`},
		{"user_avatar_shapes", `DELETE FROM user_avatar_shapes WHERE user_id = $1`},
		{"user_profile_covers", `DELETE FROM user_profile_covers WHERE user_id = $1`},
		{"user_blocks", `DELETE FROM user_blocks WHERE user_id = $1 OR blocked_user_id = $1`},
		{"user_settings", `DELETE FROM user_settings WHERE user_id = $1`},
	} {
		if _, err := tx.Exec(ctx, stmt.sql, userID); err != nil {
			return fmt.Errorf("cleanup %s: %w", stmt.name, err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit delete account tx: %w", err)
	}
	return nil
}

func (r *profileRepository) UsernameExists(ctx context.Context, username string) (bool, error) {
	var exists bool
	err := r.pool.QueryRow(ctx,
		`SELECT EXISTS(SELECT 1 FROM profiles WHERE username = $1 AND deleted_at IS NULL)`, username,
	).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check username exists: %w", err)
	}
	return exists, nil
}

// UpdateLastSeenAt двигает last_seen_at только вперёд: повтор или запоздавшее событие ничего не меняют
func (r *profileRepository) UpdateLastSeenAt(ctx context.Context, userID uuid.UUID, lastSeen time.Time) error {
	if _, err := r.pool.Exec(ctx,
		`UPDATE profiles SET last_seen_at = $1 WHERE user_id = $2 AND deleted_at IS NULL AND last_seen_at < $1`,
		lastSeen, userID,
	); err != nil {
		return fmt.Errorf("update last_seen_at: %w", err)
	}
	return nil
}

func (r *profileRepository) LastSeenAt(ctx context.Context, userIDs []uuid.UUID) (map[uuid.UUID]time.Time, error) {
	res := make(map[uuid.UUID]time.Time, len(userIDs))
	if len(userIDs) == 0 {
		return res, nil
	}
	rows, err := r.pool.Query(ctx,
		`SELECT user_id, last_seen_at FROM profiles WHERE user_id = ANY($1) AND deleted_at IS NULL`, userIDs)
	if err != nil {
		return nil, fmt.Errorf("select last_seen_at: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			id uuid.UUID
			at time.Time
		)
		if err := rows.Scan(&id, &at); err != nil {
			return nil, fmt.Errorf("scan last_seen_at: %w", err)
		}
		res[id] = at
	}
	return res, rows.Err()
}

func isDuplicateKey(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func (r *profileRepository) FindByIDsIncludeDeleted(ctx context.Context, userIDs []uuid.UUID) ([]models.Profile, error) {
	if len(userIDs) == 0 {
		return nil, nil
	}
	rows, err := r.pool.Query(ctx,
		`SELECT `+profileColumns+`
		 FROM profiles p `+profileJoins+`
		 WHERE p.user_id = ANY($1)`, userIDs,
	)
	if err != nil {
		return nil, fmt.Errorf("admin find profiles by ids: %w", err)
	}
	defer rows.Close()

	res := make([]models.Profile, 0, len(userIDs))
	for rows.Next() {
		p, err := scanProfile(rows)
		if err != nil {
			return nil, fmt.Errorf("scan admin profile: %w", err)
		}
		res = append(res, *p)
	}
	return res, rows.Err()
}

func (r *profileRepository) AdminSearch(ctx context.Context, query string, limit, offset int) ([]models.Profile, error) {
	q := strings.TrimSpace(strings.TrimPrefix(query, "@"))
	if q == "" {
		return nil, nil
	}
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	offset = max(0, offset)
	pattern := "%" + escapeLike(q) + "%"
	rows, err := r.pool.Query(ctx,
		`SELECT `+profileColumns+`
		 FROM profiles p `+profileJoins+`
		 WHERE p.username ILIKE $1 ESCAPE '\' OR p.display_name ILIKE $1 ESCAPE '\'
		 ORDER BY p.created_at DESC, p.user_id DESC
		 LIMIT $2 OFFSET $3`,
		pattern, limit, offset,
	)
	if err != nil {
		return nil, fmt.Errorf("admin search profiles: %w", err)
	}
	defer rows.Close()

	res := make([]models.Profile, 0, limit)
	for rows.Next() {
		p, err := scanProfile(rows)
		if err != nil {
			return nil, fmt.Errorf("scan admin search profile: %w", err)
		}
		res = append(res, *p)
	}
	return res, rows.Err()
}

func (r *profileRepository) AdminModerateProfile(ctx context.Context, userID uuid.UUID, clearAvatar, clearStatus, clearCover, clearShape, clearBio bool) ([]string, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin admin moderate profile tx: %w", err)
	}
	defer tx.Rollback(ctx)

	var currentAvatar *string
	if err = tx.QueryRow(ctx,
		`SELECT avatar_url FROM profiles WHERE user_id = $1 AND deleted_at IS NULL FOR UPDATE`,
		userID,
	).Scan(&currentAvatar); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, apperror.ErrNotFound
		}
		return nil, fmt.Errorf("lock profile for moderation: %w", err)
	}

	var removedURLs []string
	seen := map[string]struct{}{}
	addURL := func(u string) {
		if u == "" {
			return
		}
		if _, ok := seen[u]; ok {
			return
		}
		seen[u] = struct{}{}
		removedURLs = append(removedURLs, u)
	}

	if clearAvatar {
		if currentAvatar != nil {
			addURL(*currentAvatar)
		}
		rows, err := tx.Query(ctx, `DELETE FROM profile_avatars WHERE user_id = $1 RETURNING avatar_url`, userID)
		if err != nil {
			return nil, fmt.Errorf("delete profile avatars: %w", err)
		}
		for rows.Next() {
			var u string
			if err = rows.Scan(&u); err != nil {
				rows.Close()
				return nil, err
			}
			addURL(u)
		}
		rows.Close()
		if err = rows.Err(); err != nil {
			return nil, err
		}
	}

	if clearStatus {
		if _, err = tx.Exec(ctx, `DELETE FROM user_statuses WHERE user_id = $1`, userID); err != nil {
			return nil, fmt.Errorf("clear user status: %w", err)
		}
	}
	if clearCover {
		if _, err = tx.Exec(ctx, `DELETE FROM user_profile_covers WHERE user_id = $1`, userID); err != nil {
			return nil, fmt.Errorf("clear user cover: %w", err)
		}
	}
	if clearShape {
		if _, err = tx.Exec(ctx, `DELETE FROM user_avatar_shapes WHERE user_id = $1`, userID); err != nil {
			return nil, fmt.Errorf("clear user avatar shape: %w", err)
		}
	}

	var sets []string
	if clearAvatar {
		sets = append(sets, `avatar_url = NULL`)
	}
	if clearBio {
		sets = append(sets, `bio = NULL`)
	}
	if len(sets) > 0 {
		sets = append(sets, `updated_at = NOW()`)
		if _, err = tx.Exec(ctx, `UPDATE profiles SET `+strings.Join(sets, ", ")+` WHERE user_id = $1`, userID); err != nil {
			return nil, fmt.Errorf("update moderated profile: %w", err)
		}
	}

	keys := make([]string, 0, len(removedURLs)*2)
	for _, url := range removedURLs {
		if name, ok := media.AvatarNameFromURL(url); ok {
			keys = append(keys, media.AvatarKey(name), media.AvatarKey(media.LargeName(name)))
		}
	}
	if len(keys) > 0 {
		if _, err := tx.Exec(ctx, `INSERT INTO admin_avatar_cleanup_jobs (object_key)
			SELECT unnest($1::text[]) ON CONFLICT (object_key) DO NOTHING`, keys); err != nil {
			return nil, fmt.Errorf("enqueue profile avatar cleanup: %w", err)
		}
	}

	if err = tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit admin moderate profile tx: %w", err)
	}
	return nil, nil
}

func (r *profileRepository) AdminGetAvatarStats(ctx context.Context) (int64, int64, error) {
	var totalAvatars, usersWithAvatar int64
	if err := r.pool.QueryRow(ctx, `SELECT COUNT(*) FROM profile_avatars`).Scan(&totalAvatars); err != nil {
		return 0, 0, fmt.Errorf("count profile avatars: %w", err)
	}
	if err := r.pool.QueryRow(ctx, `SELECT COUNT(*) FROM profiles WHERE deleted_at IS NULL AND avatar_url IS NOT NULL`).Scan(&usersWithAvatar); err != nil {
		return 0, 0, fmt.Errorf("count users with avatar: %w", err)
	}
	return totalAvatars, usersWithAvatar, nil
}

func (r *profileRepository) ListAvatarCleanupJobs(ctx context.Context) ([]string, error) {
	rows, err := r.pool.Query(ctx, `SELECT object_key FROM admin_avatar_cleanup_jobs
		WHERE next_attempt_at <= NOW() ORDER BY next_attempt_at, object_key LIMIT 25`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	return keys, rows.Err()
}

func (r *profileRepository) FinishAvatarCleanupJob(ctx context.Context, key string, succeeded bool) error {
	query := `UPDATE admin_avatar_cleanup_jobs SET next_attempt_at = NOW() + interval '1 minute' WHERE object_key = $1`
	if succeeded {
		query = `DELETE FROM admin_avatar_cleanup_jobs WHERE object_key = $1`
	}
	_, err := r.pool.Exec(ctx, query, key)
	return err
}
