package api

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"go.uber.org/zap"

	authv1 "github.com/maltira/chavo-project-backend/proto/gen/go/auth/v1"
	conversationv1 "github.com/maltira/chavo-project-backend/proto/gen/go/conversation/v1"
	userv1 "github.com/maltira/chavo-project-backend/proto/gen/go/user/v1"
	"github.com/maltira/chavo-project-backend/services/api-gateway/internal/httpx"
)

// AdminHub exposes read-only WebSocket counters to the admin panel.
type AdminHub interface {
	Online(userID string) bool
	OnlineUserIDs() []string
	Len() int
}

const adminRoleKey = "admin_role"

func (h *Handler) registerAdmin(authed *gin.RouterGroup) {
	admin := authed.Group("/admin", h.requireAdmin)
	admin.GET("/me", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"id": userID(c), "role": c.GetString(adminRoleKey)})
	})
	admin.GET("/overview", h.adminOverview)
	admin.GET("/audit", h.adminAudit)
	admin.GET("/groups", h.adminGroups)
	admin.GET("/groups/:id", h.adminGroup)
	admin.POST("/groups/:id/moderate", h.adminModerateGroup)
	admin.DELETE("/groups/:id", h.adminDeleteGroup)
	admin.POST("/users/:id/moderate-profile", h.adminModerateProfile)
	admin.GET("/storage", h.adminStorage)
	admin.GET("/storage/attachments", h.adminAttachments)
	admin.DELETE("/storage/attachments/:id", h.adminDeleteAttachment)
	admin.POST("/storage/cleanup", h.adminCleanupOrphans)
	admin.GET("/users", h.adminListUsers)
	admin.GET("/users/:id", h.adminGetUser)
	for _, action := range []string{"ban", "unban", "revoke-sessions", "reset-totp", "role"} {
		admin.POST("/users/:id/"+action, func(c *gin.Context) { h.adminUserAction(c, action) })
	}
}

func (h *Handler) requireAdmin(c *gin.Context) {
	if h.authAdmin == nil {
		httpx.Unavailable(c)
		return
	}
	role, err := h.authAdmin.GetUserRole(c.Request.Context(), &authv1.GetUserRoleRequest{UserId: userID(c)})
	if err != nil {
		h.fail(c, err)
		return
	}
	if role.GetIsBanned() || (role.GetRole() != "admin" && role.GetRole() != "superadmin") {
		httpx.Abort(c, http.StatusForbidden, "Требуется доступ администратора", "ADMIN_REQUIRED")
		return
	}
	c.Header("Cache-Control", "no-store")
	c.Set(adminRoleKey, role.GetRole())
	c.Next()
}

type adminUserJSON struct {
	*authv1.AdminAuthUser
	Profile *profileJSON `json:"profile,omitempty"`
	Online  bool         `json:"online"`
}

func (h *Handler) adminUsersWithProfiles(c *gin.Context, users []*authv1.AdminAuthUser) ([]adminUserJSON, error) {
	items := make([]adminUserJSON, 0, len(users))
	profiles := make(map[string]profileJSON, len(users))
	if len(users) > 0 && h.usersInternal != nil {
		ids := make([]string, 0, len(users))
		for _, u := range users {
			ids = append(ids, u.GetId())
		}
		resp, err := h.usersInternal.AdminGetProfiles(c.Request.Context(), &userv1.AdminGetProfilesRequest{UserIds: ids})
		if err != nil {
			return nil, err
		}
		for _, p := range resp.GetProfiles() {
			profiles[p.GetUserId()] = toProfile(p)
		}
	}
	for _, u := range users {
		item := adminUserJSON{AdminAuthUser: u, Online: h.adminHub != nil && h.adminHub.Online(u.GetId())}
		if p, ok := profiles[u.GetId()]; ok {
			item.Profile = &p
		}
		items = append(items, item)
	}
	return items, nil
}

func (h *Handler) adminListUsers(c *gin.Context) {
	q := strings.TrimSpace(c.Query("q"))
	filter := c.Query("filter")
	if !slices.Contains([]string{"", "all", "active", "online", "banned", "deleted", "totp", "email", "admins"}, filter) || len([]rune(q)) > 200 {
		httpx.Abort(c, http.StatusBadRequest, "Некорректные параметры поиска", "")
		return
	}
	req := &authv1.AdminListUsersRequest{Query: q, Filter: filter, Limit: queryInt(c, "limit"), Offset: queryInt(c, "offset")}
	if q != "" && h.usersInternal != nil {
		const batchSize = 200
		for offset := int32(0); ; offset += batchSize {
			resp, err := h.usersInternal.AdminSearchProfiles(c.Request.Context(), &userv1.AdminSearchProfilesRequest{
				Query: q, Limit: batchSize, Offset: offset,
			})
			if err != nil {
				h.fail(c, err)
				return
			}
			for _, profile := range resp.GetProfiles() {
				req.UserIds = append(req.UserIds, profile.GetUserId())
			}
			if len(resp.GetProfiles()) < batchSize {
				break
			}
		}
	}
	if filter == "online" {
		if h.adminHub == nil {
			httpx.Unavailable(c)
			return
		}
		// для онлайн-выдачи объединяем профили и совпадения Auth, затем ограничиваем выдачу активными соединениями
		online := h.adminHub.OnlineUserIDs()
		if q != "" && len(online) > 0 {
			match := make(map[string]bool)
			for _, id := range req.UserIds {
				match[id] = true
			}
			for offset := int32(0); ; offset += 100 {
				resp, err := h.authAdmin.AdminListUsers(c.Request.Context(), &authv1.AdminListUsersRequest{
					Query: q, Filter: "active", UserIds: online, RestrictToUserIds: true, Limit: 100, Offset: offset,
				})
				if err != nil {
					h.fail(c, err)
					return
				}
				for _, user := range resp.GetItems() {
					match[user.GetId()] = true
				}
				if len(resp.GetItems()) < 100 {
					break
				}
			}
			online = slices.DeleteFunc(online, func(id string) bool { return !match[id] })
		}
		req.Query, req.Filter, req.UserIds, req.RestrictToUserIds = "", "active", online, true
	}
	resp, err := h.authAdmin.AdminListUsers(c.Request.Context(), req)
	if err != nil {
		h.fail(c, err)
		return
	}
	items, err := h.adminUsersWithProfiles(c, resp.GetItems())
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "total": resp.GetTotal()})
}

func (h *Handler) adminGetUser(c *gin.Context) {
	resp, err := h.authAdmin.AdminGetUser(c.Request.Context(), &authv1.AdminGetUserRequest{UserId: c.Param("id")})
	if err != nil {
		h.fail(c, err)
		return
	}
	if resp.GetUser() == nil {
		httpx.Abort(c, http.StatusNotFound, "Пользователь не найден", httpx.ReasonNotFound)
		return
	}
	items, err := h.adminUsersWithProfiles(c, []*authv1.AdminAuthUser{resp.GetUser()})
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"user": items[0], "sessions": append([]*authv1.Session{}, resp.GetSessions()...)})
}

func (h *Handler) adminUserAction(c *gin.Context, action string) {
	var body struct {
		Reason   string `json:"reason"`
		Role     string `json:"role"`
		Duration int64  `json:"duration_seconds"`
	}
	if !httpx.BindJSON(c, &body) {
		return
	}
	actor, id, ip := userID(c), c.Param("id"), c.ClientIP()
	reason := strings.TrimSpace(body.Reason)
	targetID, parseErr := uuid.Parse(id)
	if parseErr != nil || reason == "" || len([]rune(reason)) > 500 || body.Duration < 0 || body.Duration > 365*24*3600 {
		httpx.Abort(c, http.StatusBadRequest, "Укажите корректную причину и срок действия", "")
		return
	}
	id = targetID.String()
	ctx := c.Request.Context()
	target, err := h.authAdmin.GetUserRole(ctx, &authv1.GetUserRoleRequest{UserId: id})
	if err != nil {
		h.fail(c, err)
		return
	}
	if id == actor || (c.GetString(adminRoleKey) != "superadmin" &&
		(action == "role" || target.GetRole() != "user")) {
		httpx.Abort(c, http.StatusForbidden, "Операция недоступна для этой роли", "ADMIN_ACTION_FORBIDDEN")
		return
	}
	switch action {
	case "ban":
		_, err = h.authAdmin.AdminBanUser(ctx, &authv1.AdminBanUserRequest{UserId: id, ActorId: actor, IpAddress: ip, Reason: reason, DurationSeconds: body.Duration})
	case "unban":
		_, err = h.authAdmin.AdminUnbanUser(ctx, &authv1.AdminUnbanUserRequest{UserId: id, ActorId: actor, IpAddress: ip, Reason: reason})
	case "revoke-sessions":
		_, err = h.authAdmin.AdminRevokeUserSessions(ctx, &authv1.AdminRevokeUserSessionsRequest{UserId: id, ActorId: actor, IpAddress: ip, Reason: reason})
	case "reset-totp":
		_, err = h.authAdmin.AdminResetUserTOTP(ctx, &authv1.AdminResetUserTOTPRequest{UserId: id, ActorId: actor, IpAddress: ip, Reason: reason})
	case "role":
		if body.Role != "user" && body.Role != "admin" {
			httpx.Abort(c, http.StatusBadRequest, "Выберите роль user или admin", "")
			return
		}
		_, err = h.authAdmin.AdminSetUserRole(ctx, &authv1.AdminSetUserRoleRequest{UserId: id, ActorId: actor, IpAddress: ip, Reason: reason, Role: body.Role})
	}
	if err != nil {
		h.fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

type adminAuditJSON struct {
	*authv1.AuditLogEntry
	ActorProfile *profileJSON `json:"actor_profile,omitempty"`
}

func (h *Handler) adminAudit(c *gin.Context) {
	resp, err := h.authAdmin.ListAuditLogs(c.Request.Context(), &authv1.ListAuditLogsRequest{
		Action: c.Query("action"), TargetType: c.Query("target_type"), ActorId: c.Query("actor_id"),
		Query: c.Query("q"), Limit: queryInt(c, "limit"), Offset: queryInt(c, "offset"),
	})
	if err != nil {
		h.fail(c, err)
		return
	}
	raw := resp.GetItems()
	profiles := make(map[string]profileJSON)
	if h.usersInternal != nil && len(raw) > 0 {
		seen := map[string]struct{}{}
		ids := make([]string, 0, len(raw))
		for _, entry := range raw {
			aid := entry.GetActorId()
			if aid == "" || aid == uuid.Nil.String() {
				continue
			}
			if _, ok := seen[aid]; ok {
				continue
			}
			seen[aid] = struct{}{}
			ids = append(ids, aid)
		}
		if len(ids) > 0 {
			if pResp, pErr := h.usersInternal.AdminGetProfiles(c.Request.Context(), &userv1.AdminGetProfilesRequest{UserIds: ids}); pErr == nil {
				for _, p := range pResp.GetProfiles() {
					profiles[p.GetUserId()] = toProfile(p)
				}
			}
		}
	}
	items := make([]adminAuditJSON, 0, len(raw))
	for _, entry := range raw {
		item := adminAuditJSON{AuditLogEntry: entry}
		if p, ok := profiles[entry.GetActorId()]; ok {
			item.ActorProfile = &p
		}
		items = append(items, item)
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "total": resp.GetTotal()})
}

func (h *Handler) adminOverview(c *gin.Context) {
	days := int32(7)
	if c.Query("days") == "30" {
		days = 30
	}
	type checkResult struct {
		Name    string `json:"name"`
		Healthy bool   `json:"healthy"`
	}
	probes := append(slices.Clone(h.health), h.adminHealth...)
	checks := make([]checkResult, len(probes))
	ctx, cancel := context.WithTimeout(c.Request.Context(), 3*time.Second)
	defer cancel()
	var stats *authv1.GetAuthStatsResponse
	var statsErr error
	var conversationStats *conversationv1.AdminGetConversationStatsResponse
	var wg sync.WaitGroup
	wg.Go(func() { stats, statsErr = h.authAdmin.GetAuthStats(ctx, &authv1.GetAuthStatsRequest{Days: days}) })
	if h.conversationsInternal != nil {
		wg.Go(func() {
			stats, err := h.conversationsInternal.AdminGetConversationStats(ctx, &conversationv1.AdminGetConversationStatsRequest{Days: days})
			if err == nil {
				conversationStats = stats
			}
		})
	}
	for i, check := range probes {
		wg.Go(func() { checks[i] = checkResult{Name: check.Name, Healthy: check.Check(ctx) == nil} })
	}
	wg.Wait()
	slices.SortFunc(checks, func(a, b checkResult) int { return strings.Compare(a.Name, b.Name) })
	result := gin.H{"account_stats": stats, "conversation_stats": conversationStats, "services": checks, "checked_at": time.Now().UTC()}
	if statsErr != nil {
		result["account_stats"] = nil
	}
	if h.adminHub != nil {
		result["online_users"], result["ws_connections"] = len(h.adminHub.OnlineUserIDs()), h.adminHub.Len()
	}
	c.JSON(http.StatusOK, result)
}

func (h *Handler) adminGroups(c *gin.Context) {
	if h.conversationsInternal == nil {
		httpx.Unavailable(c)
		return
	}
	resp, err := h.conversationsInternal.AdminListGroups(c.Request.Context(), &conversationv1.AdminListGroupsRequest{
		Query: strings.TrimSpace(c.Query("q")), Visibility: c.Query("visibility"),
		Limit: queryInt(c, "limit"), Offset: queryInt(c, "offset"),
	})
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": append([]*conversationv1.AdminGroupSummary{}, resp.GetItems()...), "total": resp.GetTotal()})
}

type adminGroupDetailJSON struct {
	*conversationv1.AdminGroupSummary
	Admins []profileJSON `json:"admins,omitempty"`
}

func (h *Handler) adminGroup(c *gin.Context) {
	if h.conversationsInternal == nil {
		httpx.Unavailable(c)
		return
	}
	resp, err := h.conversationsInternal.AdminGetGroup(c.Request.Context(), &conversationv1.AdminGetGroupRequest{ConversationId: c.Param("id")})
	if err != nil {
		h.fail(c, err)
		return
	}
	out := adminGroupDetailJSON{AdminGroupSummary: resp.GetGroup()}
	if h.usersInternal != nil && len(resp.GetAdminIds()) > 0 {
		if pResp, pErr := h.usersInternal.AdminGetProfiles(c.Request.Context(), &userv1.AdminGetProfilesRequest{UserIds: resp.GetAdminIds()}); pErr == nil {
			byID := make(map[string]profileJSON, len(pResp.GetProfiles()))
			for _, p := range pResp.GetProfiles() {
				byID[p.GetUserId()] = toProfile(p)
			}
			for _, aid := range resp.GetAdminIds() {
				if p, ok := byID[aid]; ok {
					out.Admins = append(out.Admins, p)
				}
			}
		}
	}
	c.JSON(http.StatusOK, out)
}

func (h *Handler) adminStorage(c *gin.Context) {
	if h.conversationsInternal == nil {
		httpx.Unavailable(c)
		return
	}
	resp, err := h.conversationsInternal.AdminGetStorageStats(c.Request.Context(), &conversationv1.AdminGetStorageStatsRequest{})
	if err != nil {
		h.fail(c, err)
		return
	}
	result := gin.H{"attachments": resp}
	if h.usersInternal != nil {
		avatars, err := h.usersInternal.AdminGetAvatarStats(c.Request.Context(), &userv1.AdminGetAvatarStatsRequest{})
		if err == nil {
			result["avatars"] = avatars
		}
	}
	if h.adminAvatarStats != nil {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 3*time.Second)
		defer cancel()
		count, size, err := h.adminAvatarStats(ctx)
		if err == nil {
			result["avatar_objects"] = gin.H{"count": count, "total_bytes": size}
		}
	}
	c.JSON(http.StatusOK, result)
}

func (h *Handler) adminAttachments(c *gin.Context) {
	if h.conversationsInternal == nil {
		httpx.Unavailable(c)
		return
	}
	resp, err := h.conversationsInternal.AdminListAttachments(c.Request.Context(), &conversationv1.AdminListAttachmentsRequest{
		Kind: c.Query("kind"), Query: strings.TrimSpace(c.Query("q")), OnlyOrphans: c.Query("orphans") == "true",
		Limit: queryInt(c, "limit"), Offset: queryInt(c, "offset"),
	})
	if err != nil {
		h.fail(c, err)
		return
	}
	// административный список отдаёт метаданные, не ключи MinIO и не ссылки для чтения вложений
	for _, item := range resp.GetItems() {
		if attachment := item.GetAttachment(); attachment != nil {
			attachment.ObjectKey, attachment.ThumbKey = "", nil
		}
	}
	c.JSON(http.StatusOK, gin.H{"items": append([]*conversationv1.AdminAttachmentItem{}, resp.GetItems()...), "total": resp.GetTotal()})
}

type adminModerationBody struct {
	Reason           string `json:"reason"`
	ClearAvatar      bool   `json:"clear_avatar"`
	ClearDescription bool   `json:"clear_description"`
	ClearStatus      bool   `json:"clear_status"`
	ClearCover       bool   `json:"clear_cover"`
	ClearAvatarShape bool   `json:"clear_avatar_shape"`
	ClearBio         bool   `json:"clear_bio"`
	MakePrivate      bool   `json:"make_private"`
	ResetInvite      bool   `json:"reset_invite"`
}

func readAdminModeration(c *gin.Context) (string, adminModerationBody, bool) {
	var body adminModerationBody
	if !httpx.BindJSON(c, &body) {
		return "", body, false
	}
	id, err := uuid.Parse(c.Param("id"))
	body.Reason = strings.TrimSpace(body.Reason)
	if err != nil || body.Reason == "" || len([]rune(body.Reason)) > 500 {
		httpx.Abort(c, http.StatusBadRequest, "Укажите объект и причину", "")
		return "", body, false
	}
	return id.String(), body, true
}

func (h *Handler) auditModeration(c *gin.Context, action, targetType, id string, body adminModerationBody) bool {
	ip := c.ClientIP()
	reason := body.Reason
	body.Reason = ""
	details, _ := json.Marshal(body)
	detailJSON := string(details)
	_, err := h.authAdmin.RecordAuditLog(c.Request.Context(), &authv1.RecordAuditLogRequest{
		ActorId: userID(c), Action: action, TargetType: targetType, TargetId: id,
		Reason: &reason, IpAddress: &ip, DetailsJson: &detailJSON,
	})
	if err != nil {
		h.fail(c, err)
		return false
	}
	return true
}

func (h *Handler) adminModerateGroup(c *gin.Context) {
	if h.conversationsInternal == nil || h.media == nil {
		httpx.Unavailable(c)
		return
	}
	id, body, ok := readAdminModeration(c)
	if !ok {
		return
	}
	if !body.ClearAvatar && !body.ClearStatus && !body.ClearCover && !body.ClearAvatarShape && !body.ClearDescription && !body.MakePrivate && !body.ResetInvite {
		httpx.Abort(c, http.StatusBadRequest, "Выберите действие", "")
		return
	}
	if !h.auditModeration(c, "group.moderation_requested", "group", id, body) {
		return
	}
	_, err := h.conversationsInternal.AdminModerateGroup(c.Request.Context(), &conversationv1.AdminModerateGroupRequest{
		ConversationId: id, ClearAvatar: body.ClearAvatar, ClearDescription: body.ClearDescription, ClearStatus: body.ClearStatus,
		ClearCover: body.ClearCover, ClearAvatarShape: body.ClearAvatarShape, MakePrivate: body.MakePrivate, ResetInvite: body.ResetInvite,
	})
	if err != nil {
		h.fail(c, err)
		return
	}
	h.auditAdminOutcome(c, "group.moderated", "group", id, body.Reason)
	c.Status(http.StatusNoContent)
}

func (h *Handler) adminModerateProfile(c *gin.Context) {
	if h.usersInternal == nil || h.media == nil {
		httpx.Unavailable(c)
		return
	}
	id, body, ok := readAdminModeration(c)
	if !ok {
		return
	}
	if !body.ClearAvatar && !body.ClearStatus && !body.ClearCover && !body.ClearAvatarShape && !body.ClearBio {
		httpx.Abort(c, http.StatusBadRequest, "Выберите действие", "")
		return
	}
	ctx := c.Request.Context()
	target, err := h.authAdmin.GetUserRole(ctx, &authv1.GetUserRoleRequest{UserId: id})
	if err != nil {
		h.fail(c, err)
		return
	}
	if id == userID(c) || (c.GetString(adminRoleKey) != "superadmin" && target.GetRole() != "user") {
		httpx.Abort(c, http.StatusForbidden, "Операция недоступна для этой роли", "ADMIN_ACTION_FORBIDDEN")
		return
	}
	if !h.auditModeration(c, "user.profile_moderation_requested", "user", id, body) {
		return
	}
	_, err = h.usersInternal.AdminModerateProfile(ctx, &userv1.AdminModerateProfileRequest{
		UserId: id, ClearAvatar: body.ClearAvatar, ClearStatus: body.ClearStatus, ClearCover: body.ClearCover,
		ClearAvatarShape: body.ClearAvatarShape, ClearBio: body.ClearBio,
	})
	if err != nil {
		h.fail(c, err)
		return
	}
	h.auditAdminOutcome(c, "user.profile_moderated", "user", id, body.Reason)
	c.Status(http.StatusNoContent)
}

func (h *Handler) adminCleanupOrphans(c *gin.Context) {
	if h.conversationsInternal == nil || h.media == nil {
		httpx.Unavailable(c)
		return
	}
	var body struct {
		Reason string `json:"reason"`
	}
	if !httpx.BindJSON(c, &body) {
		return
	}
	reason := strings.TrimSpace(body.Reason)
	if reason == "" || len([]rune(reason)) > 500 {
		httpx.Abort(c, http.StatusBadRequest, "Укажите причину очистки", "")
		return
	}
	ip := c.ClientIP()
	_, err := h.authAdmin.RecordAuditLog(c.Request.Context(), &authv1.RecordAuditLogRequest{
		ActorId: userID(c), Action: "storage.cleanup_requested", TargetType: "storage", TargetId: "orphans",
		Reason: &reason, IpAddress: &ip,
	})
	if err != nil {
		h.fail(c, err)
		return
	}
	resp, err := h.conversationsInternal.AdminCleanupOrphans(c.Request.Context(), &conversationv1.AdminCleanupOrphansRequest{OlderThanHours: 24})
	if err != nil {
		h.fail(c, err)
		return
	}
	h.auditAdminOutcome(c, "storage.cleanup_queued", "storage", "orphans", reason)
	c.JSON(http.StatusAccepted, gin.H{"queued_count": resp.GetDeletedCount(), "queued_bytes": resp.GetFreedBytes()})
}

func (h *Handler) adminDeleteGroup(c *gin.Context) {
	if h.conversationsInternal == nil || h.media == nil {
		httpx.Unavailable(c)
		return
	}
	id, body, ok := readAdminModeration(c)
	if !ok || !h.auditModeration(c, "group.delete_requested", "group", id, body) {
		return
	}
	if _, err := h.conversationsInternal.AdminDeleteGroup(c.Request.Context(), &conversationv1.AdminDeleteGroupRequest{ConversationId: id}); err != nil {
		h.fail(c, err)
		return
	}
	h.auditAdminOutcome(c, "group.deleted", "group", id, body.Reason)
	c.Status(http.StatusNoContent)
}

func (h *Handler) adminDeleteAttachment(c *gin.Context) {
	if h.conversationsInternal == nil || h.media == nil {
		httpx.Unavailable(c)
		return
	}
	id, body, ok := readAdminModeration(c)
	if !ok || !h.auditModeration(c, "storage.attachment_delete_requested", "attachment", id, body) {
		return
	}
	if _, err := h.conversationsInternal.AdminDeleteAttachment(c.Request.Context(), &conversationv1.AdminDeleteAttachmentRequest{AttachmentId: id}); err != nil {
		h.fail(c, err)
		return
	}
	h.auditAdminOutcome(c, "storage.attachment_deleted", "attachment", id, body.Reason)
	c.Status(http.StatusNoContent)
}

func (h *Handler) auditAdminOutcome(c *gin.Context, action, targetType, id, reason string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), 2*time.Second)
	defer cancel()
	ip := c.ClientIP()
	if _, err := h.authAdmin.RecordAuditLog(ctx, &authv1.RecordAuditLogRequest{
		ActorId: userID(c), Action: action, TargetType: targetType, TargetId: id, Reason: &reason, IpAddress: &ip,
	}); err != nil {
		h.log.Error("Failed to record admin action outcome", zap.String("action", action), zap.String("target_id", id), zap.Error(err))
	}
}
