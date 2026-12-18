DROP TABLE IF EXISTS admin_audit_logs;

DROP INDEX IF EXISTS idx_users_created_at;
DROP INDEX IF EXISTS idx_users_banned;
DROP INDEX IF EXISTS idx_users_role_admin;

ALTER TABLE users
    DROP COLUMN IF EXISTS banned_by,
    DROP COLUMN IF EXISTS ban_reason,
    DROP COLUMN IF EXISTS banned_until,
    DROP COLUMN IF EXISTS banned_at,
    DROP COLUMN IF EXISTS role;
