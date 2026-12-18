package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/segmentio/kafka-go"
	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"

	authv1 "github.com/maltira/chavo-project-backend/proto/gen/go/auth/v1"
	conversationv1 "github.com/maltira/chavo-project-backend/proto/gen/go/conversation/v1"
	userv1 "github.com/maltira/chavo-project-backend/proto/gen/go/user/v1"
	"github.com/maltira/chavo-project-backend/services/api-gateway/config"
	"github.com/maltira/chavo-project-backend/services/api-gateway/internal/api"
	"github.com/maltira/chavo-project-backend/services/api-gateway/internal/auth"
	"github.com/maltira/chavo-project-backend/services/api-gateway/internal/events"
	"github.com/maltira/chavo-project-backend/services/api-gateway/internal/hub"
	"github.com/maltira/chavo-project-backend/services/api-gateway/internal/linkpreview"
	"github.com/maltira/chavo-project-backend/services/api-gateway/internal/media"
	"github.com/maltira/chavo-project-backend/services/api-gateway/internal/presence"
	"github.com/maltira/chavo-project-backend/services/api-gateway/internal/profile"
	"github.com/maltira/chavo-project-backend/services/api-gateway/internal/ratelimit"
	"github.com/maltira/chavo-project-backend/services/api-gateway/internal/reqctx"
	"github.com/maltira/chavo-project-backend/services/api-gateway/internal/ws"
	"github.com/maltira/chavo-project-backend/services/api-gateway/pkg/logger"
	appredis "github.com/maltira/chavo-project-backend/services/api-gateway/pkg/redis"
)

type App struct {
	cfg      *config.Config
	log      *zap.Logger
	rdb      *redis.Client
	conns    []*grpc.ClientConn
	hub      *hub.Hub
	presence *presence.Service
	consumer *events.Consumer
	cleanup  *storageCleanup
	server   *http.Server
}

func New() (*App, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, fmt.Errorf("failed to load config: %w", err)
	}

	if err = logger.Init(cfg.Env); err != nil {
		return nil, fmt.Errorf("failed to init logger: %w", err)
	}
	log := logger.Log

	rdb, err := appredis.NewClient(context.Background(), cfg.RedisURL, log)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to redis: %w", err)
	}
	a := &App{cfg: cfg, log: log, rdb: rdb}

	// grpc.NewClient не подключается сразу: сервис может стартовать позже Gateway.
	dial := func(addr string) (*grpc.ClientConn, error) {
		conn, err := grpc.NewClient(addr,
			grpc.WithTransportCredentials(insecure.NewCredentials()),
			grpc.WithUnaryInterceptor(reqctx.ClientInterceptor(cfg.GRPCTimeout)),
		)
		if err != nil {
			return nil, fmt.Errorf("grpc client %s: %w", addr, err)
		}
		a.conns = append(a.conns, conn)
		return conn, nil
	}
	authConn, err := dial(cfg.AuthAddr)
	if err != nil {
		a.Close()
		return nil, err
	}
	userConn, err := dial(cfg.UserAddr)
	if err != nil {
		a.Close()
		return nil, err
	}
	convConn, err := dial(cfg.ConversationAddr)
	if err != nil {
		a.Close()
		return nil, err
	}

	health := []api.HealthCheck{{Name: "redis", Check: func(ctx context.Context) error { return rdb.Ping(ctx).Err() }}}
	for name, conn := range map[string]*grpc.ClientConn{"auth-service": authConn, "user-service": userConn, "conversation-service": convConn} {
		client := healthpb.NewHealthClient(conn)
		health = append(health, api.HealthCheck{Name: name, Check: func(ctx context.Context) error {
			resp, err := client.Check(ctx, &healthpb.HealthCheckRequest{})
			if err != nil {
				return err
			}
			if resp.GetStatus() != healthpb.HealthCheckResponse_SERVING {
				return fmt.Errorf("status %s", resp.GetStatus())
			}
			return nil
		}})
	}

	var limits api.Limits
	if limits.API, err = ratelimit.ParseRule("api", cfg.RateLimitAPI); err != nil {
		a.Close()
		return nil, err
	}
	if limits.Messages, err = ratelimit.ParseRule("messages", cfg.RateLimitMessages); err != nil {
		a.Close()
		return nil, err
	}
	if limits.Upload, err = ratelimit.ParseRule("upload", cfg.RateLimitUpload); err != nil {
		a.Close()
		return nil, err
	}
	wsRule, err := ratelimit.ParseRule("ws", cfg.RateLimitWS)
	if err != nil {
		a.Close()
		return nil, err
	}
	wsOpts := ws.DefaultOptions()
	wsOpts.MessageLimit, wsOpts.MessageWindow = wsRule.Limit, wsRule.Window

	// Gateway один: записи ws:user:* от прошлого запуска принадлежат соединениям, которых уже нет.
	registry := hub.NewRedisRegistry(rdb)
	resetCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	n, err := registry.Reset(resetCtx)
	cancel()
	if err != nil {
		a.Close()
		return nil, fmt.Errorf("failed to reset ws registry: %w", err)
	}
	log.Info("Stale WS connections cleared", zap.Int("keys", n))
	a.hub = hub.New(registry, log)

	authClient := authv1.NewAuthServiceClient(authConn)
	userInternal := userv1.NewUserInternalServiceClient(userConn)
	convInternal := conversationv1.NewConversationInternalServiceClient(convConn)
	profiles := profile.NewGate(profile.NewRedisCache(rdb), userInternal, log)
	a.presence = presence.New(a.hub, userInternal, convInternal,
		presence.NewKafkaPublisher(cfg.KafkaBrokers, log), presence.DefaultOptions(), log)
	typingSvc := ws.NewTypingService(a.hub, convInternal, log)
	wsHandler, err := ws.New(ws.Deps{
		Auth: authClient, Profiles: profiles, Hub: a.hub, Presence: a.presence, Typing: typingSvc,
		Origin: cfg.FrontendOrigin, Options: wsOpts, Log: log,
	})
	if err != nil {
		a.Close()
		return nil, err
	}
	previews := linkpreview.NewFetcher(linkpreview.NewRedisCache(rdb), log).WithSigningSecret(cfg.JWTSecret)
	attSigner := media.NewSigner(cfg.JWTSecret)
	sessions := auth.NewRedisSessions(rdb)
	evRouter := events.NewRouter(a.hub, a.presence, profiles, events.DefaultOptions(), log).
		WithSessions(sessions).
		WithImageProxy(previews).
		WithAttachmentSigner(attSigner)
	evRouter.SetMembershipCache(typingSvc)
	a.consumer = events.NewConsumer(cfg.KafkaBrokers, evRouter, log)

	store, err := media.NewS3(media.S3Config{
		Endpoint: cfg.S3Endpoint, Bucket: cfg.S3Bucket, Region: cfg.S3Region,
		AccessKey: cfg.S3AccessKey, SecretKey: cfg.S3SecretKey,
	})
	if err != nil {
		a.Close()
		return nil, err
	}
	if err = ensureBucket(store, log); err != nil {
		a.Close()
		return nil, err
	}

	adminHealth := []api.HealthCheck{
		{Name: "MinIO", Check: store.CheckBucket},
		{Name: "Kafka", Check: func(ctx context.Context) error {
			var brokerErrors []error
			for _, address := range cfg.KafkaBrokers {
				conn, err := kafka.DialContext(ctx, "tcp", address)
				if err == nil {
					_ = conn.SetDeadline(time.Now().Add(time.Second))
					_, err = conn.Brokers()
					_ = conn.Close()
					if err == nil {
						return nil
					}
				}
				brokerErrors = append(brokerErrors, err)
			}
			return fmt.Errorf("Kafka metadata unavailable: %w", errors.Join(brokerErrors...))
		}},
	}
	for name, conn := range map[string]*grpc.ClientConn{"Auth": authConn, "User": userConn, "Conversation": convConn} {
		client := healthpb.NewHealthClient(conn)
		adminHealth = append(adminHealth, api.HealthCheck{Name: "PostgreSQL · " + name, Check: func(ctx context.Context) error {
			resp, err := client.Check(ctx, &healthpb.HealthCheckRequest{Service: "postgres"})
			if err != nil {
				return err
			}
			if resp.GetStatus() != healthpb.HealthCheckResponse_SERVING {
				return errors.New("database unavailable")
			}
			return nil
		}})
	}
	a.cleanup = &storageCleanup{conversations: convInternal, users: userInternal, store: store, log: log}

	if cfg.Env == "production" {
		gin.SetMode(gin.ReleaseMode)
	}
	router, err := api.NewRouter(api.Deps{
		Auth:                  authClient,
		AuthAdmin:             authv1.NewAuthAdminServiceClient(authConn),
		AdminHub:              a.hub,
		AdminHealth:           adminHealth,
		AdminAvatarStats:      store.AvatarObjectStats,
		Users:                 userv1.NewUserServiceClient(userConn),
		UsersInternal:         userInternal,
		Conversations:         conversationv1.NewConversationServiceClient(convConn),
		ConversationsInternal: convInternal,
		Verifier:              auth.NewVerifier(cfg.JWTSecret, sessions),
		Profiles:              profiles,
		Health:                health,
		Limiter:               ratelimit.New(ratelimit.NewRedisCounter(rdb)),
		Limits:                limits,
		WS:                    wsHandler.Handle,
		Media:                 store,
		AttachmentSigner:      attSigner,
		Previews:              previews,
		TrustedProxies:        cfg.TrustedProxies,
		Log:                   log,
	})
	if err != nil {
		a.Close()
		return nil, fmt.Errorf("failed to build router: %w", err)
	}

	a.server = &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	return a, nil
}

func Run() error {
	application, err := New()
	if err != nil {
		return err
	}
	defer application.Close()
	return application.Start()
}

// Start обслуживает HTTP до SIGINT/SIGTERM.
func (a *App) Start() error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	consumerCtx, stopConsumer := context.WithCancel(context.Background())
	consumerDone := make(chan struct{})
	cleanupDone := make(chan struct{})
	go func() {
		defer close(cleanupDone)
		a.cleanup.run(consumerCtx)
	}()
	go func() {
		defer close(consumerDone)
		a.consumer.Run(consumerCtx)
	}()
	defer func() {
		stopConsumer()
		<-consumerDone
		<-cleanupDone
		if err := a.consumer.Close(); err != nil {
			a.log.Error("Kafka consumer close failed", zap.Error(err))
		}
	}()

	serverErr := make(chan error, 1)
	go func() {
		a.log.Info("API Gateway starting", zap.String("port", a.cfg.Port))
		serverErr <- a.server.ListenAndServe()
	}()

	select {
	case err := <-serverErr:
		return fmt.Errorf("http server failed: %w", err)
	case <-ctx.Done():
		a.log.Info("Shutting down server...")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := a.server.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		a.log.Error("Server forced to shutdown", zap.Error(err))
	}
	// Shutdown не трогает hijacked-соединения: WebSocket закрывает Hub (код 1001), снимая их с учёта в Redis.
	if err := a.hub.Shutdown(shutdownCtx); err != nil {
		a.log.Error("WS connections not closed in time", zap.Error(err))
	}
	// Соединений больше нет: offline объявляется всем сразу, без задержки.
	if err := a.presence.Shutdown(shutdownCtx); err != nil {
		a.log.Error("Presence events not flushed", zap.Error(err))
	}

	a.log.Info("Server exited gracefully")
	return nil
}

func (a *App) Close() {
	for _, conn := range a.conns {
		_ = conn.Close()
	}
	if a.rdb != nil {
		appredis.Close(a.rdb, a.log)
	}
	logger.Sync()
}

// ensureBucket создаёт бакет для загруженных файлов; хранилище могло подняться позже Gateway - повторяем
func ensureBucket(store *media.S3, log *zap.Logger) error {
	const attempts = 10
	var err error
	for i := 1; i <= attempts; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err = store.EnsureBucket(ctx)
		cancel()
		if err == nil {
			return nil
		}
		log.Warn("Media storage is not ready", zap.Int("attempt", i), zap.Error(err))
		time.Sleep(time.Duration(i) * time.Second)
	}
	return fmt.Errorf("media storage: %w", err)
}
