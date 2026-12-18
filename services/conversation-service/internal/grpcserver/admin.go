package grpcserver

import (
	"context"
	"errors"
	"time"

	"fmt"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	conversationv1 "github.com/maltira/chavo-project-backend/proto/gen/go/conversation/v1"
	"github.com/maltira/chavo-project-backend/services/conversation-service/internal/models"
	"github.com/maltira/chavo-project-backend/services/conversation-service/internal/repository"
	"github.com/maltira/chavo-project-backend/services/conversation-service/internal/service"
)

// WithAdminDB enables internal administrative read operations.
func (s *Server) WithAdminDB(db repository.DBTX) *Server {
	s.adminDB = db
	return s
}

func (s *Server) AdminGetConversationStats(ctx context.Context, req *conversationv1.AdminGetConversationStatsRequest) (*conversationv1.AdminGetConversationStatsResponse, error) {
	if s.adminDB == nil {
		return nil, status.Error(codes.Unavailable, "admin database unavailable")
	}
	days := req.GetDays()
	if days != 30 {
		days = 7
	}
	out := &conversationv1.AdminGetConversationStatsResponse{}
	if err := s.adminDB.QueryRow(ctx, `
		SELECT COUNT(*) FILTER (WHERE conversation_type = 'group'),
		       COUNT(*) FILTER (WHERE conversation_type = 'group' AND visibility = 'public'),
		       COUNT(*) FILTER (WHERE conversation_type = 'group' AND visibility = 'private'),
		       COUNT(*) FILTER (WHERE conversation_type = 'direct')
		FROM conversations`).Scan(&out.TotalGroups, &out.PublicGroups, &out.PrivateGroups, &out.TotalDirects); err != nil {
		return nil, fmt.Errorf("count conversations: %w", err)
	}
	if err := s.adminDB.QueryRow(ctx, `
		SELECT COUNT(*), COUNT(*) FILTER (WHERE created_at >= NOW() - interval '24 hours'),
		       COUNT(*) FILTER (WHERE created_at >= NOW() - interval '7 days')
		FROM messages WHERE kind = 'user' AND deleted_at IS NULL`).Scan(&out.TotalMessages, &out.Messages_24H, &out.Messages_7D); err != nil {
		return nil, fmt.Errorf("count messages: %w", err)
	}
	if err := s.adminDB.QueryRow(ctx, `
		SELECT COUNT(*) FILTER (WHERE published_at IS NULL AND failed_at IS NULL),
		       COUNT(*) FILTER (WHERE failed_at IS NOT NULL) FROM outbox_events`).Scan(&out.PendingOutbox, &out.FailedOutbox); err != nil {
		return nil, fmt.Errorf("count conversation outbox: %w", err)
	}
	rows, err := s.adminDB.Query(ctx, `
		WITH days AS (
			SELECT generate_series((NOW() AT TIME ZONE 'UTC')::date - ($1::int - 1),
			                       (NOW() AT TIME ZONE 'UTC')::date, interval '1 day')::date AS day
		), totals AS (
			SELECT (created_at AT TIME ZONE 'UTC')::date AS day, COUNT(*) AS count
			FROM messages
			WHERE kind = 'user' AND deleted_at IS NULL
			  AND created_at >= (((NOW() AT TIME ZONE 'UTC')::date - ($1::int - 1))::timestamp AT TIME ZONE 'UTC')
			GROUP BY 1
		)
		SELECT days.day::text, COALESCE(totals.count, 0)
		FROM days LEFT JOIN totals USING (day) ORDER BY days.day`, days)
	if err != nil {
		return nil, fmt.Errorf("query daily message totals: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		item := &conversationv1.ConversationDailyCount{}
		if err := rows.Scan(&item.Date, &item.Count); err != nil {
			return nil, fmt.Errorf("scan daily message total: %w", err)
		}
		out.MessagesByDay = append(out.MessagesByDay, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read daily message totals: %w", err)
	}
	return out, nil
}

func (s *Server) AdminGetStorageStats(ctx context.Context, _ *conversationv1.AdminGetStorageStatsRequest) (*conversationv1.AdminGetStorageStatsResponse, error) {
	if s.adminDB == nil {
		return nil, status.Error(codes.Unavailable, "admin database unavailable")
	}
	out := &conversationv1.AdminGetStorageStatsResponse{}
	rows, err := s.adminDB.Query(ctx, `
		SELECT kind, COUNT(*), COALESCE(SUM(size_bytes), 0),
		       COUNT(*) FILTER (WHERE message_id IS NULL AND created_at <= NOW() - interval '24 hours'),
		       COALESCE(SUM(size_bytes) FILTER (WHERE message_id IS NULL AND created_at <= NOW() - interval '24 hours'), 0)
		FROM message_attachments GROUP BY kind ORDER BY kind`)
	if err != nil {
		return nil, fmt.Errorf("query attachment statistics: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		item := &conversationv1.AttachmentKindStat{}
		var orphanCount, orphanBytes int64
		if err := rows.Scan(&item.Kind, &item.Count, &item.TotalBytes, &orphanCount, &orphanBytes); err != nil {
			return nil, fmt.Errorf("scan attachment statistics: %w", err)
		}
		out.ByKind = append(out.ByKind, item)
		out.TotalCount += item.Count
		out.TotalBytes += item.TotalBytes
		out.OrphanCount += orphanCount
		out.OrphanBytes += orphanBytes
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read attachment statistics: %w", err)
	}
	rows.Close()
	if err := s.adminDB.QueryRow(ctx, `SELECT COUNT(*) FROM conversation_avatars`).Scan(&out.GroupAvatarsCount); err != nil {
		return nil, fmt.Errorf("count group avatars: %w", err)
	}
	return out, nil
}

func (s *Server) AdminListGroups(ctx context.Context, req *conversationv1.AdminListGroupsRequest) (*conversationv1.AdminListGroupsResponse, error) {
	if s.adminDB == nil {
		return nil, status.Error(codes.Unavailable, "admin database unavailable")
	}
	limit, offset := page(req.GetLimit(), req.GetOffset(), 25, 100)
	visibility, query := req.GetVisibility(), req.GetQuery()
	if visibility == "all" {
		visibility = ""
	}
	if visibility != "" && visibility != "public" && visibility != "private" {
		return nil, status.Error(codes.InvalidArgument, "invalid visibility")
	}
	const filter = `WHERE c.conversation_type = 'group' AND ($1 = '' OR c.visibility = $1)
		AND ($2 = '' OR strpos(lower(COALESCE(c.name, '')), lower($2)) > 0 OR strpos(lower(COALESCE(c.public_slug, '')), lower($2)) > 0)`
	out := &conversationv1.AdminListGroupsResponse{}
	if err := s.adminDB.QueryRow(ctx, `SELECT COUNT(*) FROM conversations c `+filter, visibility, query).Scan(&out.Total); err != nil {
		return nil, fmt.Errorf("count admin groups: %w", err)
	}
	rows, err := s.adminDB.Query(ctx, adminGroupColumns+filter+`
		ORDER BY c.created_at DESC, c.id DESC LIMIT $3 OFFSET $4`, visibility, query, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("list admin groups: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		group, err := scanAdminGroup(rows)
		if err != nil {
			return nil, err
		}
		out.Items = append(out.Items, group)
	}
	return out, rows.Err()
}

const adminGroupColumns = `
	SELECT c.id::text, c.visibility, c.name, c.description, c.avatar_url, c.public_slug,
	       c.created_at, c.updated_at, c.last_message_at,
	       cs.icon, cs.text, cs.background, cs.foreground, cs.expires_at,
	       sh.shape, sh.color, pc.color, pc.pattern,
	       (SELECT COUNT(*) FROM conversation_members cm WHERE cm.conversation_id = c.id),
	       (SELECT COUNT(*) FROM messages m WHERE m.conversation_id = c.id AND m.kind = 'user' AND m.deleted_at IS NULL),
	       (SELECT COUNT(*) FROM conversation_members cm WHERE cm.conversation_id = c.id AND cm.member_role = 'admin'),
	       (SELECT COUNT(*) FROM conversation_bans cb WHERE cb.conversation_id = c.id),
	       (SELECT COUNT(*) FROM conversation_join_requests jr WHERE jr.conversation_id = c.id AND jr.request_status = 'pending')
	FROM conversations c
	LEFT JOIN conversation_statuses cs ON cs.conversation_id = c.id AND (cs.expires_at IS NULL OR cs.expires_at > NOW())
	LEFT JOIN conversation_avatar_shapes sh ON sh.conversation_id = c.id
	LEFT JOIN conversation_profile_covers pc ON pc.conversation_id = c.id `

func scanAdminGroup(row interface{ Scan(...any) error }) (*conversationv1.AdminGroupSummary, error) {
	group := &conversationv1.Conversation{ConversationType: "group"}
	out := &conversationv1.AdminGroupSummary{Conversation: group}
	var (
		created, updated, last     time.Time
		stIcon, stText, stBg, stFg *string
		stExpires                  *time.Time
		shShape, shColor           *string
		pcColor, pcPattern         *string
	)
	if err := row.Scan(
		&group.Id, &group.Visibility, &group.Name, &group.Description, &group.AvatarUrl, &group.Slug,
		&created, &updated, &last,
		&stIcon, &stText, &stBg, &stFg, &stExpires,
		&shShape, &shColor, &pcColor, &pcPattern,
		&out.MembersCount, &out.MessagesCount, &out.AdminsCount,
		&out.BansCount, &out.PendingJoinRequests,
	); err != nil {
		return nil, err
	}
	group.CreatedAt, group.UpdatedAt, group.LastMessageAt = timestamppb.New(created), timestamppb.New(updated), timestamppb.New(last)
	if stIcon != nil && stText != nil && stBg != nil && stFg != nil {
		group.Status = toStatus(&models.Status{
			Icon: *stIcon, Text: *stText, Background: *stBg, Foreground: *stFg, ExpiresAt: stExpires,
		})
	}
	if shShape != nil && shColor != nil {
		group.AvatarShape = toAvatarShape(&models.AvatarShape{Shape: *shShape, Color: *shColor})
	}
	if pcColor != nil {
		pattern := ""
		if pcPattern != nil {
			pattern = *pcPattern
		}
		group.ProfileCover = toProfileCover(&models.ProfileCover{Color: *pcColor, Pattern: pattern})
	}
	return out, nil
}

func (s *Server) AdminGetGroup(ctx context.Context, req *conversationv1.AdminGetGroupRequest) (*conversationv1.AdminGetGroupResponse, error) {
	if s.adminDB == nil {
		return nil, status.Error(codes.Unavailable, "admin database unavailable")
	}
	id, err := uuid.Parse(req.GetConversationId())
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "invalid group ID")
	}
	group, err := scanAdminGroup(s.adminDB.QueryRow(ctx, adminGroupColumns+`WHERE c.id = $1 AND c.conversation_type = 'group'`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, status.Error(codes.NotFound, "group not found")
	}
	if err != nil {
		return nil, fmt.Errorf("get admin group: %w", err)
	}
	rows, err := s.adminDB.Query(ctx,
		`SELECT user_id::text FROM conversation_members WHERE conversation_id = $1 AND member_role = 'admin' ORDER BY joined_at ASC`,
		id,
	)
	if err != nil {
		return nil, fmt.Errorf("list admin group admins: %w", err)
	}
	defer rows.Close()
	var adminIDs []string
	for rows.Next() {
		var uid string
		if err = rows.Scan(&uid); err != nil {
			return nil, fmt.Errorf("scan group admin id: %w", err)
		}
		adminIDs = append(adminIDs, uid)
	}
	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("read group admin ids: %w", err)
	}
	return &conversationv1.AdminGetGroupResponse{Group: group, AdminIds: adminIDs}, nil
}

func (s *Server) AdminListAttachments(ctx context.Context, req *conversationv1.AdminListAttachmentsRequest) (*conversationv1.AdminListAttachmentsResponse, error) {
	if s.adminDB == nil {
		return nil, status.Error(codes.Unavailable, "admin database unavailable")
	}
	limit, offset := page(req.GetLimit(), req.GetOffset(), 25, 100)
	kind, query := req.GetKind(), req.GetQuery()
	const filter = ` WHERE ($1 = '' OR kind = $1)
		AND ($2 = '' OR id::text = lower($2))
		AND (NOT $3 OR (message_id IS NULL AND created_at <= NOW() - interval '24 hours'))`
	out := &conversationv1.AdminListAttachmentsResponse{}
	if err := s.adminDB.QueryRow(ctx, `SELECT COUNT(*) FROM message_attachments`+filter,
		kind, query, req.GetOnlyOrphans()).Scan(&out.Total); err != nil {
		return nil, fmt.Errorf("count admin attachments: %w", err)
	}
	rows, err := s.adminDB.Query(ctx, `SELECT id::text, kind, file_name, mime_type, size_bytes,
		message_id::text, conversation_id::text, uploader_id::text, created_at FROM message_attachments`+filter+
		` ORDER BY created_at DESC, id DESC LIMIT $4 OFFSET $5`, kind, query, req.GetOnlyOrphans(), limit, offset)
	if err != nil {
		return nil, fmt.Errorf("list admin attachments: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		attachment := &conversationv1.MessageAttachment{}
		item := &conversationv1.AdminAttachmentItem{Attachment: attachment}
		var created time.Time
		if err := rows.Scan(&attachment.Id, &attachment.Kind, &attachment.FileName, &attachment.MimeType, &attachment.SizeBytes,
			&item.MessageId, &item.ConversationId, &item.UploaderId, &created); err != nil {
			return nil, fmt.Errorf("scan admin attachment: %w", err)
		}
		item.CreatedAt = timestamppb.New(created)
		out.Items = append(out.Items, item)
	}
	return out, rows.Err()
}

func (s *Server) AdminModerateGroup(ctx context.Context, req *conversationv1.AdminModerateGroupRequest) (*conversationv1.AdminModerateGroupResponse, error) {
	actor, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.GetConversationId())
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "invalid group ID")
	}
	avatars, err := s.groups.Moderate(ctx, actor, id, service.ModerateGroupInput{
		ClearAvatar: req.GetClearAvatar(), ClearDescription: req.GetClearDescription(), ClearStatus: req.GetClearStatus(),
		ClearCover: req.GetClearCover(), ClearAvatarShape: req.GetClearAvatarShape(),
		MakePrivate: req.GetMakePrivate(), ResetInvite: req.GetResetInvite(),
	})
	if err != nil {
		return nil, err
	}
	var group *conversationv1.AdminGroupSummary
	if s.adminDB != nil {
		group, _ = scanAdminGroup(s.adminDB.QueryRow(ctx, adminGroupColumns+`WHERE c.id = $1 AND c.conversation_type = 'group'`, id))
	}
	return &conversationv1.AdminModerateGroupResponse{Group: group, RemovedAvatarUrls: avatars}, nil
}

func (s *Server) AdminCleanupOrphans(ctx context.Context, req *conversationv1.AdminCleanupOrphansRequest) (*conversationv1.AdminCleanupOrphansResponse, error) {
	if s.adminDB == nil {
		return nil, status.Error(codes.Unavailable, "admin database unavailable")
	}
	hours := req.GetOlderThanHours()
	if hours < 24 {
		hours = 24
	}
	result := &conversationv1.AdminCleanupOrphansResponse{}
	err := s.adminDB.QueryRow(ctx, `
		WITH batch AS (
			SELECT id FROM message_attachments
			WHERE message_id IS NULL AND created_at <= NOW() - ($1::int * interval '1 hour')
			ORDER BY created_at, id LIMIT 500 FOR UPDATE SKIP LOCKED
		), removed AS (
			DELETE FROM message_attachments a USING batch
			WHERE a.id = batch.id AND a.message_id IS NULL
			RETURNING object_key, thumb_key, size_bytes
		), enqueued AS (
			INSERT INTO admin_storage_cleanup_jobs (object_key)
			SELECT object_key FROM removed UNION SELECT thumb_key FROM removed WHERE thumb_key IS NOT NULL
			ON CONFLICT (object_key) DO NOTHING
		)
		SELECT COUNT(*), COALESCE(SUM(size_bytes), 0) FROM removed`, hours).Scan(&result.DeletedCount, &result.FreedBytes)
	if err != nil {
		return nil, fmt.Errorf("enqueue orphan cleanup: %w", err)
	}
	return result, nil
}

func (s *Server) ListStorageCleanupJobs(ctx context.Context, _ *conversationv1.ListStorageCleanupJobsRequest) (*conversationv1.ListStorageCleanupJobsResponse, error) {
	if s.adminDB == nil {
		return nil, status.Error(codes.Unavailable, "admin database unavailable")
	}
	rows, err := s.adminDB.Query(ctx, `
		SELECT j.object_key FROM admin_storage_cleanup_jobs j
		WHERE j.next_attempt_at <= NOW()
		  AND NOT EXISTS (SELECT 1 FROM message_attachments a WHERE a.object_key = j.object_key OR a.thumb_key = j.object_key)
		ORDER BY j.next_attempt_at, j.object_key LIMIT 25`)
	if err != nil {
		return nil, fmt.Errorf("list storage cleanup jobs: %w", err)
	}
	defer rows.Close()
	response := &conversationv1.ListStorageCleanupJobsResponse{}
	for rows.Next() {
		job := &conversationv1.StorageCleanupJob{}
		if err := rows.Scan(&job.ObjectKey); err != nil {
			return nil, err
		}
		response.Items = append(response.Items, job)
	}
	return response, rows.Err()
}

func (s *Server) FinishStorageCleanupJob(ctx context.Context, req *conversationv1.FinishStorageCleanupJobRequest) (*conversationv1.FinishStorageCleanupJobResponse, error) {
	if s.adminDB == nil {
		return nil, status.Error(codes.Unavailable, "admin database unavailable")
	}
	query := `UPDATE admin_storage_cleanup_jobs SET next_attempt_at = NOW() + interval '1 minute' WHERE object_key = $1`
	if req.GetSucceeded() {
		query = `DELETE FROM admin_storage_cleanup_jobs WHERE object_key = $1`
	}
	if _, err := s.adminDB.Exec(ctx, query, req.GetObjectKey()); err != nil {
		return nil, fmt.Errorf("finish storage cleanup job: %w", err)
	}
	return &conversationv1.FinishStorageCleanupJobResponse{}, nil
}

func (s *Server) AdminDeleteGroup(ctx context.Context, req *conversationv1.AdminDeleteGroupRequest) (*conversationv1.AdminDeleteGroupResponse, error) {
	actor, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.GetConversationId())
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "invalid group ID")
	}
	if err := s.groups.AdminDelete(ctx, actor, id); err != nil {
		return nil, err
	}
	return &conversationv1.AdminDeleteGroupResponse{}, nil
}

func (s *Server) AdminDeleteAttachment(ctx context.Context, req *conversationv1.AdminDeleteAttachmentRequest) (*conversationv1.AdminDeleteAttachmentResponse, error) {
	actor, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.GetAttachmentId())
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "invalid attachment ID")
	}
	if err := s.msgs.AdminDeleteAttachment(ctx, actor, id); err != nil {
		return nil, err
	}
	return &conversationv1.AdminDeleteAttachmentResponse{}, nil
}
