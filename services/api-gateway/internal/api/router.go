// Package api — внешний HTTP API: разбор запроса → gRPC-вызов сервиса → JSON прежнего формата.
package api

import (
	"context"
	"fmt"
	"net/http"
	"net/netip"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	authv1 "github.com/maltira/chavo-project-backend/proto/gen/go/auth/v1"
	conversationv1 "github.com/maltira/chavo-project-backend/proto/gen/go/conversation/v1"
	userv1 "github.com/maltira/chavo-project-backend/proto/gen/go/user/v1"
	"github.com/maltira/chavo-project-backend/services/api-gateway/internal/auth"
	"github.com/maltira/chavo-project-backend/services/api-gateway/internal/httpx"
	"github.com/maltira/chavo-project-backend/services/api-gateway/internal/linkpreview"
	"github.com/maltira/chavo-project-backend/services/api-gateway/internal/media"
	"github.com/maltira/chavo-project-backend/services/api-gateway/internal/middleware"
	"github.com/maltira/chavo-project-backend/services/api-gateway/internal/profile"
	"github.com/maltira/chavo-project-backend/services/api-gateway/internal/ratelimit"
)

const maxBodyBytes = 1 << 20

// HealthCheck — проверка зависимости для GET /health.
type HealthCheck struct {
	Name  string
	Check func(ctx context.Context) error
}

type Deps struct {
	Auth                  authv1.AuthServiceClient
	AuthAdmin             authv1.AuthAdminServiceClient
	AdminHub              AdminHub
	AdminHealth           []HealthCheck
	AdminAvatarStats      func(context.Context) (int64, int64, error)
	Users                 userv1.UserServiceClient
	UsersInternal         userv1.UserInternalServiceClient
	Conversations         conversationv1.ConversationServiceClient
	ConversationsInternal conversationv1.ConversationInternalServiceClient
	Verifier              *auth.Verifier
	Profiles              *profile.Gate
	Health                []HealthCheck
	// WS — обработчик GET /ws (nil — без WebSocket).
	WS gin.HandlerFunc
	// Limiter — лимиты по пользователю (nil — без лимитов): Limits.API на все авторизованные запросы,
	// Limits.Messages — дополнительно на отправку сообщений.
	Limiter *ratelimit.Limiter
	Limits  Limits
	// Media - хранилище загруженных файлов (nil - без загрузки аватарок и вложений и без /media)
	Media media.Store
	// AttachmentSigner - подпись короткоживущих ссылок на вложения сообщений
	AttachmentSigner *media.Signer
	// Previews - загрузчик OpenGraph-превью ссылок (nil - превью отключены)
	Previews *linkpreview.Fetcher
	// TrustedProxies — IP или CIDR; пусто = не доверять никому.
	TrustedProxies []string
	Log            *zap.Logger
}

type Limits struct {
	API      ratelimit.Rule
	Messages ratelimit.Rule
	// Upload - дополнительно на загрузку фото
	Upload ratelimit.Rule
}

type Handler struct {
	auth                  authv1.AuthServiceClient
	authAdmin             authv1.AuthAdminServiceClient
	adminHub              AdminHub
	adminHealth           []HealthCheck
	adminAvatarStats      func(context.Context) (int64, int64, error)
	users                 userv1.UserServiceClient
	usersInternal         userv1.UserInternalServiceClient
	conversations         conversationv1.ConversationServiceClient
	conversationsInternal conversationv1.ConversationInternalServiceClient
	verifier              *auth.Verifier
	profiles              *profile.Gate
	health                []HealthCheck
	proxies               proxies
	media                 media.Store
	attachmentSigner      *media.Signer
	previews              *linkpreview.Fetcher
	log                   *zap.Logger
}

func (h *Handler) fail(c *gin.Context, err error) {
	httpx.GRPCError(c, h.log, err)
}

func parseProxies(list []string) (proxies, error) {
	res := make(proxies, 0, len(list))
	for _, s := range list {
		if p, err := netip.ParsePrefix(s); err == nil {
			res = append(res, p.Masked())
			continue
		}
		a, err := netip.ParseAddr(s)
		if err != nil {
			return nil, fmt.Errorf("invalid trusted proxy %q", s)
		}
		a = a.Unmap()
		res = append(res, netip.PrefixFrom(a, a.BitLen()))
	}
	return res, nil
}

func NewRouter(d Deps) (*gin.Engine, error) {
	px, err := parseProxies(d.TrustedProxies)
	if err != nil {
		return nil, err
	}
	h := &Handler{
		auth: d.Auth, authAdmin: d.AuthAdmin, adminHub: d.AdminHub, adminHealth: d.AdminHealth, adminAvatarStats: d.AdminAvatarStats, users: d.Users, usersInternal: d.UsersInternal,
		conversations: d.Conversations, conversationsInternal: d.ConversationsInternal,
		verifier: d.Verifier, profiles: d.Profiles, health: d.Health, proxies: px,
		media: d.Media, attachmentSigner: d.AttachmentSigner, previews: d.Previews, log: d.Log,
	}

	r := gin.New()
	// Без доверенных прокси ClientIP = адрес соединения; X-Forwarded-For принимается только от nginx.
	if err := r.SetTrustedProxies(d.TrustedProxies); err != nil {
		return nil, err
	}
	r.RemoteIPHeaders = []string{"X-Forwarded-For"}
	r.HandleMethodNotAllowed = true
	r.NoRoute(func(c *gin.Context) { httpx.Abort(c, http.StatusNotFound, "Не найдено", httpx.ReasonNotFound) })
	r.NoMethod(func(c *gin.Context) {
		httpx.Abort(c, http.StatusMethodNotAllowed, "Метод не поддерживается", "")
	})
	// загрузка вложений допускает до 26 МиБ; остальные маршруты ограничены 1 МиБ
	r.Use(middleware.Recovery(d.Log), middleware.Trace(), middleware.Logger(d.Log), func(c *gin.Context) {
		limit := int64(maxBodyBytes)
		if c.Request.Method == http.MethodPost && c.Request.URL.Path == "/api/media/attachments" {
			limit = maxAttachmentBodyBytes
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
		c.Next()
	})

	r.GET("/health", h.healthCheck)
	if d.WS != nil {
		r.GET("/ws", d.WS)
	}
	// загруженные файлы: публичная отдача по неугадываемому имени, nginx кеширует
	if d.Media != nil {
		r.GET("/media/avatars/:name", h.serveAvatar)
	}

	api := r.Group("/api")

	// Публичные маршруты.
	pub := api.Group("/auth")
	pub.POST("/register", h.register)
	pub.GET("/register/verify", h.verifyRegister)
	pub.POST("/login", h.login)
	pub.POST("/otp/verify", h.verifyOTP)
	pub.POST("/otp/resend", h.resendOTP)
	pub.POST("/refresh", h.refresh)
	pub.POST("/logout", h.logout)
	pub.POST("/reset/request", h.requestReset)
	pub.POST("/reset/confirm", h.confirmReset)

	// каталог кастомизации публичный: иконки и сроки статусов, фигуры за аватаром
	api.GET("/customization", h.customization)
	// прокси картинок OpenGraph: защищён HMAC-подписью (браузер грузит через <img> без Authorization)
	api.GET("/link-preview/image", h.serveLinkPreviewImage)
	// приватные вложения сообщений: авторизация по Bearer-токену или короткоживущей HMAC-подписи
	if d.Media != nil {
		api.GET("/media/attachments/:id", h.serveAttachment)
	}

	// Авторизованные, профиль не нужен: управление аккаунтом и создание профиля.
	authed := api.Group("", middleware.Authenticate(d.Verifier, d.Log))
	sendLimit := []gin.HandlerFunc{}
	uploadLimit := []gin.HandlerFunc{}
	if d.Limiter != nil {
		authed.Use(middleware.RateLimit(d.Limiter, d.Limits.API, d.Log))
		sendLimit = append(sendLimit, middleware.RateLimit(d.Limiter, d.Limits.Messages, d.Log))
		if d.Limits.Upload.Limit > 0 {
			uploadLimit = append(uploadLimit, middleware.RateLimit(d.Limiter, d.Limits.Upload, d.Log))
		}
	}
	h.registerAdmin(authed)
	authed.POST("/auth/change-password", h.changePassword)
	authed.GET("/auth/sessions", h.listSessions)
	authed.DELETE("/auth/sessions/:session_id", h.terminateSession)
	authed.GET("/auth/2fa", h.getTwoFactor)
	authed.POST("/auth/2fa/totp/setup", h.setupTOTP)
	authed.POST("/auth/2fa/totp/confirm", h.confirmTOTP)
	authed.POST("/auth/2fa/method", h.switchTwoFactorMethod)
	authed.POST("/auth/2fa/backup-codes/regenerate", h.regenerateBackupCodes)
	authed.DELETE("/auth/account", h.deleteAccount)
	authed.POST("/users", h.createProfile)
	authed.GET("/users/me", h.getMe)

	// Всё остальное — только с профилем.
	p := authed.Group("", middleware.RequireProfile(d.Profiles, d.Log))

	p.GET("/users", h.searchProfiles)
	p.PATCH("/users/me", h.updateMe)
	p.GET("/users/me/blocked", h.listBlocked)
	p.GET("/users/me/settings", h.getSettings)
	p.PATCH("/users/me/settings", h.updateSettings)
	p.POST("/users/me/status", h.setMyStatus)
	p.DELETE("/users/me/status", h.clearMyStatus)
	p.POST("/users/me/avatar-shape", h.setMyAvatarShape)
	p.DELETE("/users/me/avatar-shape", h.clearMyAvatarShape)
	p.POST("/users/me/profile-cover", h.setMyProfileCover)
	p.DELETE("/users/me/profile-cover", h.clearMyProfileCover)
	p.GET("/users/me/avatars", h.listMyAvatars)
	p.POST("/users/me/avatars/:id/select", h.selectMyAvatar)
	if d.Media != nil {
		p.POST("/users/me/avatar", append(uploadLimit, h.uploadMyAvatar)...)
		p.DELETE("/users/me/avatar", h.deleteMyAvatar)
		p.DELETE("/users/me/avatars/:id", h.deleteMyAvatarPhoto)
	}
	p.GET("/users/:user_id", h.getProfile)
	p.GET("/users/:user_id/avatars", h.listUserAvatars)
	p.GET("/users/:user_id/block-status", h.blockStatus)
	p.POST("/users/:user_id/block", h.block)
	p.DELETE("/users/:user_id/block", h.unblock)

	conv := p.Group("/conversations")
	conv.GET("", h.listConversations)
	conv.GET("/search", h.searchGroups)
	conv.POST("", h.createGroup)
	conv.GET("/:id", h.getConversation)
	conv.PATCH("/:id", h.updateGroup)
	conv.DELETE("/:id", h.deleteConversation)
	conv.POST("/:id/clear", h.clearHistory)
	conv.POST("/:id/status", h.setGroupStatus)
	conv.DELETE("/:id/status", h.clearGroupStatus)
	conv.POST("/:id/avatar-shape", h.setGroupAvatarShape)
	conv.DELETE("/:id/avatar-shape", h.clearGroupAvatarShape)
	conv.POST("/:id/profile-cover", h.setGroupProfileCover)
	conv.DELETE("/:id/profile-cover", h.clearGroupProfileCover)
	if d.Media != nil {
		conv.POST("/:id/avatar", append(uploadLimit, h.uploadGroupAvatar)...)
		conv.DELETE("/:id/avatars/:photo_id", h.deleteGroupAvatarPhoto)
		conv.DELETE("/:id/avatar", h.deleteGroupAvatar)
	}
	conv.POST("/:id/mute", h.muteChat)
	conv.DELETE("/:id/mute", h.unmuteChat)
	conv.POST("/:id/archive", h.archiveChat(true))
	conv.DELETE("/:id/archive", h.archiveChat(false))
	conv.POST("/:id/pin", h.pinChat(true))
	conv.DELETE("/:id/pin", h.pinChat(false))
	conv.GET("/:id/avatars", h.listGroupAvatars)
	conv.POST("/:id/avatars/:photo_id/select", h.selectGroupAvatar)
	conv.POST("/:id/join", h.joinGroup)
	conv.POST("/:id/invite-link/regenerate", h.regenerateInvite)
	conv.POST("/:id/join-requests", h.requestJoin)
	conv.GET("/:id/join-requests", h.listJoinRequests)
	conv.POST("/:id/join-requests/:request_id/approve", h.approveJoinRequest)
	conv.POST("/:id/join-requests/:request_id/reject", h.rejectJoinRequest)
	conv.GET("/:id/members", h.listMembers)
	conv.GET("/:id/members/search", h.searchMembers)
	conv.POST("/:id/members", h.addMembers)
	conv.POST("/:id/members/:user_id", h.setMemberRole)
	conv.DELETE("/:id/members/:user_id", h.removeMember)
	conv.GET("/:id/bans", h.listBans)
	conv.DELETE("/:id/bans/:user_id", h.unban)
	conv.POST("/:id/read", h.markRead)
	conv.GET("/:id/messages/:message_id/readers", h.listReaders)
	conv.GET("/:id/mentions/unread", h.listUnreadMentions)
	conv.GET("/:id/attachments", h.listConversationAttachments)
	conv.GET("/:id/pins", h.listPins)
	conv.POST("/:id/pins", h.pinMessage)
	conv.DELETE("/:id/pins/:message_id", h.unpinMessage)

	p.GET("/invites/:token", h.inviteInfo)
	p.GET("/link-preview", h.getLinkPreview)
	if d.Media != nil {
		p.POST("/media/attachments", append(uploadLimit, h.uploadAttachment)...)
		p.DELETE("/media/attachments/:id", h.deletePendingAttachment)
	}

	msg := p.Group("/messages")
	msg.GET("", h.listMessages)
	msg.POST("", append(sendLimit, h.sendMessage)...)
	// пересылка создаёт сообщения - под тем же лимитом, что и отправка
	msg.POST("/forward", append(sendLimit, h.forwardMessages)...)
	msg.POST("/delete", h.deleteMessages)
	msg.GET("/:message_id", h.getMessage)
	msg.PATCH("/:message_id", h.editMessage)
	msg.DELETE("/:message_id", h.deleteMessage)
	msg.POST("/:message_id/reactions", h.addReaction)
	msg.DELETE("/:message_id/reactions", h.removeReaction)

	return r, nil
}

func (h *Handler) healthCheck(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
	defer cancel()
	for _, hc := range h.health {
		if err := hc.Check(ctx); err != nil {
			h.log.Warn("health check failed", zap.String("dependency", hc.Name), zap.Error(err))
			c.JSON(http.StatusServiceUnavailable, gin.H{"status": "unavailable"})
			return
		}
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}
