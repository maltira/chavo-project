package models

import (
	"time"

	"github.com/google/uuid"
)

const (
	TwoFactorEmail = "email"
	TwoFactorTOTP  = "totp"

	RoleUser       = "user"
	RoleAdmin      = "admin"
	RoleSuperAdmin = "superadmin"
)

func ValidRole(role string) bool {
	return role == RoleUser || role == RoleAdmin || role == RoleSuperAdmin
}

func IsAdminRole(role string) bool {
	return role == RoleAdmin || role == RoleSuperAdmin
}

type User struct {
	ID              uuid.UUID  `json:"id"`
	Email           string     `json:"email"`
	PasswordHash    string     `json:"-"`
	EmailVerified   bool       `json:"email_verified"`
	TwoFactorMethod string     `json:"two_factor_method"`
	TOTPSecretEnc   []byte     `json:"-"`
	TOTPVerifiedAt  *time.Time `json:"totp_verified_at,omitempty"`
	Role            string     `json:"role"`
	BannedAt        *time.Time `json:"banned_at,omitempty"`
	BannedUntil     *time.Time `json:"banned_until,omitempty"`
	BanReason       *string    `json:"ban_reason,omitempty"`
	BannedBy        *uuid.UUID `json:"banned_by,omitempty"`

	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
	DeletedAt *time.Time `json:"deleted_at,omitempty"`
}

// IsBanned возвращает true, если аккаунт заблокирован в момент now
func (u *User) IsBanned(now time.Time) bool {
	if u == nil || u.BannedAt == nil {
		return false
	}
	return u.BannedUntil == nil || u.BannedUntil.After(now)
}

type AdminAuthUser struct {
	User
	ActiveSessions int32
}

type DailyCount struct {
	Date  string
	Count int64
}

type AuthStats struct {
	TotalUsers         int64
	VerifiedUsers      int64
	BannedUsers        int64
	DeletedUsers       int64
	TOTPUsers          int64
	AdminUsers         int64
	NewUsers24h        int64
	NewUsers7d         int64
	ActiveSessions     int64
	PendingOutbox      int64
	FailedOutbox       int64
	RegistrationsByDay []DailyCount
}

type AuditLogEntry struct {
	ID          int64
	ActorID     uuid.UUID
	Action      string
	TargetType  string
	TargetID    string
	Reason      *string
	DetailsJSON *string
	IPAddress   *string
	CreatedAt   time.Time
}
