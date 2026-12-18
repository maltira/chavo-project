package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	authv1 "github.com/maltira/chavo-project-backend/proto/gen/go/auth/v1"
	conversationv1 "github.com/maltira/chavo-project-backend/proto/gen/go/conversation/v1"
	userv1 "github.com/maltira/chavo-project-backend/proto/gen/go/user/v1"
)

type fakeAdmin struct {
	authv1.UnimplementedAuthAdminServiceServer
	mu    sync.Mutex
	roles map[string]string
	bans  chan *authv1.AdminBanUserRequest
}

func (s *fakeAdmin) changeRole(id, role string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.roles[id] = role
}

func (s *fakeAdmin) GetUserRole(_ context.Context, req *authv1.GetUserRoleRequest) (*authv1.GetUserRoleResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	role := s.roles[req.GetUserId()]
	if role == "" {
		role = "user"
	}
	return &authv1.GetUserRoleResponse{Role: role}, nil
}

func (s *fakeAdmin) AdminBanUser(_ context.Context, req *authv1.AdminBanUserRequest) (*authv1.AdminBanUserResponse, error) {
	s.bans <- req
	return &authv1.AdminBanUserResponse{}, nil
}

func (s *fakeAdmin) RecordAuditLog(context.Context, *authv1.RecordAuditLogRequest) (*authv1.RecordAuditLogResponse, error) {
	return &authv1.RecordAuditLogResponse{Id: 1}, nil
}

func (s *fakeAdmin) ListAuditLogs(context.Context, *authv1.ListAuditLogsRequest) (*authv1.ListAuditLogsResponse, error) {
	return &authv1.ListAuditLogsResponse{
		Items: []*authv1.AuditLogEntry{
			{Id: 1, ActorId: "00000000-0000-0000-0000-000000000000", Action: "user.role_bootstrap", TargetType: "user", TargetId: "u1"},
		},
		Total: 1,
	}, nil
}

func (u *fakeUsers) AdminModerateProfile(context.Context, *userv1.AdminModerateProfileRequest) (*userv1.AdminModerateProfileResponse, error) {
	return &userv1.AdminModerateProfileResponse{}, nil
}

func (u *fakeUsers) AdminGetProfiles(_ context.Context, req *userv1.AdminGetProfilesRequest) (*userv1.AdminGetProfilesResponse, error) {
	out := make([]*userv1.Profile, 0, len(req.GetUserIds()))
	for _, id := range req.GetUserIds() {
		out = append(out, &userv1.Profile{UserId: id, Username: "user_" + id[:4], DisplayName: "User"})
	}
	return &userv1.AdminGetProfilesResponse{Profiles: out}, nil
}

func (f *fakeConversations) AdminGetGroup(_ context.Context, req *conversationv1.AdminGetGroupRequest) (*conversationv1.AdminGetGroupResponse, error) {
	return &conversationv1.AdminGetGroupResponse{
		Group: &conversationv1.AdminGroupSummary{
			Conversation: &conversationv1.Conversation{Id: req.GetConversationId(), ConversationType: "group", Visibility: "public"},
			AdminsCount:  1,
		},
		AdminIds: []string{uuid.NewString()},
	}, nil
}

func (f *fakeConversations) AdminModerateGroup(context.Context, *conversationv1.AdminModerateGroupRequest) (*conversationv1.AdminModerateGroupResponse, error) {
	return &conversationv1.AdminModerateGroupResponse{}, nil
}

func TestAdminGateAndBanActor(t *testing.T) {
	e := newEnv(t)
	actor, token := e.login(t, false)
	target, _ := e.login(t, false)
	const me = "/api/admin/me"
	if w := e.do(http.MethodGet, me, "", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("guest: %d %s", w.Code, w.Body.String())
	}
	if w := e.do(http.MethodGet, me, token, ""); w.Code != http.StatusForbidden {
		t.Fatalf("ordinary user: %d %s", w.Code, w.Body.String())
	}
	e.admin.changeRole(actor, "admin")
	if w := e.do(http.MethodGet, me, token, ""); w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("admin: %d %s", w.Code, w.Body.String())
	}
	path := "/api/admin/users/" + target + "/ban"
	e.admin.changeRole(target, "superadmin")
	if w := e.do(http.MethodPost, path, token, `{"reason":"test"}`); w.Code != http.StatusForbidden {
		t.Fatalf("protected target: %d %s", w.Code, w.Body.String())
	}
	e.admin.changeRole(target, "user")
	if w := e.do(http.MethodPost, path, token, `{"reason":"  spam  ","actor_id":"ignored","ip_address":"ignored","duration_seconds":3600}`); w.Code != http.StatusNoContent {
		t.Fatalf("ban: %d %s", w.Code, w.Body.String())
	}
	select {
	case req := <-e.admin.bans:
		if req.GetActorId() != actor || req.GetUserId() != target ||
			req.GetReason() != "spam" || req.GetDurationSeconds() != 3600 || strings.TrimSpace(req.GetIpAddress()) == "" ||
			req.GetIpAddress() == "ignored" {
			t.Fatalf("unexpected ban request: %v", req)
		}
	default:
		t.Fatal("ban was not forwarded")
	}
	e.admin.changeRole(actor, "user")
	if w := e.do(http.MethodGet, me, token, ""); w.Code != http.StatusForbidden {
		t.Fatalf("demoted admin: %d %s", w.Code, w.Body.String())
	}
}

func TestAdminModerationAuditAndGroupDetail(t *testing.T) {
	e := newEnv(t)
	actor, token := e.login(t, false)
	target, _ := e.login(t, false)
	e.admin.changeRole(actor, "admin")

	if w := e.do(http.MethodPost, "/api/admin/users/"+target+"/moderate-profile", token, `{"reason":"nsfw","clear_avatar_shape":true}`); w.Code != http.StatusNoContent {
		t.Fatalf("moderate profile shape: %d %s", w.Code, w.Body.String())
	}
	gid := uuid.NewString()
	if w := e.do(http.MethodPost, "/api/admin/groups/"+gid+"/moderate", token, `{"reason":"nsfw","clear_avatar_shape":true}`); w.Code != http.StatusNoContent {
		t.Fatalf("moderate group shape: %d %s", w.Code, w.Body.String())
	}

	w := e.do(http.MethodGet, "/api/admin/groups/"+gid, token, "")
	if w.Code != http.StatusOK {
		t.Fatalf("get group: %d %s", w.Code, w.Body.String())
	}
	var groupResp struct {
		Admins []struct {
			UserID string `json:"user_id"`
		} `json:"admins"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &groupResp); err != nil || len(groupResp.Admins) != 1 {
		t.Fatalf("group detail admins: %s (%v)", w.Body.String(), err)
	}

	w = e.do(http.MethodGet, "/api/admin/audit", token, "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"total":1`) {
		t.Fatalf("audit list: %d %s", w.Code, w.Body.String())
	}
}
