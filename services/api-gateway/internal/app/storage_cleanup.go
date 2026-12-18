package app

import (
	"context"
	"strings"
	"time"

	"go.uber.org/zap"

	conversationv1 "github.com/maltira/chavo-project-backend/proto/gen/go/conversation/v1"
	userv1 "github.com/maltira/chavo-project-backend/proto/gen/go/user/v1"
	pmedia "github.com/maltira/chavo-project-backend/proto/media"
	"github.com/maltira/chavo-project-backend/services/api-gateway/internal/media"
)

type storageCleanup struct {
	conversations conversationv1.ConversationInternalServiceClient
	users         userv1.UserInternalServiceClient
	store         media.Store
	log           *zap.Logger
}

func (w *storageCleanup) run(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		w.process(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (w *storageCleanup) process(ctx context.Context) {
	jobs, err := w.conversations.ListStorageCleanupJobs(ctx, &conversationv1.ListStorageCleanupJobsRequest{})
	if err != nil && ctx.Err() == nil {
		w.log.Warn("Storage cleanup jobs unavailable", zap.Error(err))
	}
	for _, job := range jobs.GetItems() {
		if ctx.Err() != nil {
			return
		}
		key := job.GetObjectKey()
		_, err := w.conversations.FinishStorageCleanupJob(ctx, &conversationv1.FinishStorageCleanupJobRequest{
			ObjectKey: key, Succeeded: w.deleteObject(ctx, key),
		})
		if err != nil && ctx.Err() == nil {
			w.log.Warn("Storage cleanup acknowledgement failed", zap.Error(err))
		}
	}

	avatars, err := w.users.ListAvatarCleanupJobs(ctx, &userv1.ListAvatarCleanupJobsRequest{})
	if err != nil && ctx.Err() == nil {
		w.log.Warn("Avatar cleanup jobs unavailable", zap.Error(err))
	}
	for _, key := range avatars.GetObjectKeys() {
		if ctx.Err() != nil {
			return
		}
		_, err := w.users.FinishAvatarCleanupJob(ctx, &userv1.FinishAvatarCleanupJobRequest{
			ObjectKey: key, Succeeded: w.deleteObject(ctx, key),
		})
		if err != nil && ctx.Err() == nil {
			w.log.Warn("Avatar cleanup acknowledgement failed", zap.Error(err))
		}
	}
}

func (w *storageCleanup) deleteObject(ctx context.Context, key string) bool {
	name, avatar := strings.CutPrefix(key, pmedia.AvatarsDir)
	if !pmedia.ValidAttachmentKey(key) && !(avatar && pmedia.ValidAvatarFile(name)) {
		w.log.Error("Invalid key in storage cleanup job")
		return false
	}
	deleteCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	err := w.store.Delete(deleteCtx, key)
	if err != nil && ctx.Err() == nil {
		w.log.Warn("Storage cleanup will retry", zap.Error(err))
	}
	return err == nil
}
