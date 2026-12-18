package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/maltira/chavo-project-backend/proto/grpcx"
	"github.com/maltira/chavo-project-backend/services/auth-service/config"
	"github.com/maltira/chavo-project-backend/services/auth-service/internal/app"
	"github.com/maltira/chavo-project-backend/services/auth-service/internal/models"
	"github.com/maltira/chavo-project-backend/services/auth-service/internal/repository"
	"github.com/maltira/chavo-project-backend/services/auth-service/pkg/postgres"
)

func main() {
	// `auth healthcheck` — проверка контейнера в compose через grpc.health.v1.
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := grpcx.HealthProbe(ctx, "localhost:"+os.Getenv("PORT")); err != nil {
			log.Fatal(err)
		}
		return
	}

	// `auth promote <email> [superadmin|admin|user]` — CLI-утилита выдачи системной роли
	if len(os.Args) > 1 && os.Args[1] == "promote" {
		if len(os.Args) < 3 {
			log.Fatal("usage: auth promote <email> [superadmin|admin|user]")
		}
		email := os.Args[2]
		role := models.RoleSuperAdmin
		if len(os.Args) >= 4 {
			role = os.Args[3]
		}
		if !models.ValidRole(role) {
			log.Fatalf("invalid role %q (expected user, admin or superadmin)", role)
		}
		cfg, err := config.Load()
		if err != nil {
			log.Fatalf("load config: %v", err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		pool, err := postgres.NewPool(ctx, cfg.DatabaseURL)
		if err != nil {
			log.Fatalf("connect db: %v", err)
		}
		defer postgres.ClosePool(pool)
		if err := repository.NewUserRepository(pool).SetRoleByEmail(ctx, email, role); err != nil {
			log.Fatalf("set role: %v", err)
		}
		fmt.Printf("ok: %s -> %s\n", email, role)
		return
	}

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
