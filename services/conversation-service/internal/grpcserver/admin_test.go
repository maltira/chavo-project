package grpcserver_test

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	conversationv1 "github.com/maltira/chavo-project-backend/proto/gen/go/conversation/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestAdminGroupAndAttachmentLifecycle(t *testing.T) {
	c := start(t)
	memberID := uuid.New()
	member, admin := as(memberID), as(uuid.New())
	g, err := c.api.CreateGroup(member, &conversationv1.CreateGroupRequest{
		Name: "Admin test group", Visibility: "public", Slug: str("admin_test_group"),
	})
	if err != nil {
		t.Fatal(err)
	}
	id := g.GetConversation().GetId()
	if _, err := c.api.SetGroupAvatarShape(member, &conversationv1.SetGroupAvatarShapeRequest{
		ConversationId: id, Shape: "bun", Color: "#D97757",
	}); err != nil {
		t.Fatal(err)
	}
	list, err := c.internal.AdminListGroups(admin, &conversationv1.AdminListGroupsRequest{Query: "admin_test_group", Visibility: "public"})
	if err != nil || list.GetTotal() != 1 || list.GetItems()[0].GetConversation().GetAvatarShape().GetShape() != "bun" {
		t.Fatalf("list admin groups: %v, %v", list, err)
	}
	if _, err := c.internal.AdminModerateGroup(admin, &conversationv1.AdminModerateGroupRequest{
		ConversationId: id, MakePrivate: true, ClearAvatarShape: true,
	}); err != nil {
		t.Fatal(err)
	}
	group, err := c.internal.AdminGetGroup(admin, &conversationv1.AdminGetGroupRequest{ConversationId: id})
	if err != nil || group.GetGroup().GetConversation().GetVisibility() != "private" ||
		group.GetGroup().GetConversation().GetSlug() != "" ||
		group.GetGroup().GetConversation().GetAvatarShape() != nil ||
		len(group.GetAdminIds()) != 1 || group.GetAdminIds()[0] != memberID.String() {
		t.Fatalf("group after moderation: %v, %v", group, err)
	}

	const key = "attachments/" + "11223344556677889900aabbccddeeff.jpg"
	attachment, err := c.api.CreateAttachment(member, &conversationv1.CreateAttachmentRequest{
		Kind: "image", ObjectKey: key, FileName: "example.jpg", MimeType: "image/jpeg", SizeBytes: 100,
	})
	if err != nil {
		t.Fatal(err)
	}
	attachmentID := attachment.GetAttachment().GetId()
	attached, err := c.api.SendMessage(member, &conversationv1.SendMessageRequest{
		ConversationId: &id, AttachmentIds: []string{attachmentID},
	})
	if err != nil {
		t.Fatal(err)
	}
	attachmentList, err := c.internal.AdminListAttachments(admin, &conversationv1.AdminListAttachmentsRequest{Query: attachmentID})
	if err != nil || attachmentList.GetTotal() != 1 || attachmentList.GetItems()[0].GetAttachment().GetObjectKey() != "" {
		t.Fatalf("admin attachment metadata: %v, %v", attachmentList, err)
	}
	stats, err := c.internal.AdminGetConversationStats(admin, &conversationv1.AdminGetConversationStatsRequest{Days: 7})
	if err != nil || stats.GetTotalGroups() != 1 || len(stats.GetMessagesByDay()) != 7 {
		t.Fatalf("overview: %v, %v", stats, err)
	}
	if _, err := c.internal.AdminDeleteAttachment(admin, &conversationv1.AdminDeleteAttachmentRequest{AttachmentId: attachmentID}); err != nil {
		t.Fatal(err)
	}
	msg, err := c.api.GetMessage(member, &conversationv1.GetMessageRequest{MessageId: attached.GetMessage().GetId()})
	if err != nil || !msg.GetMessage().GetIsDeleted() {
		t.Fatalf("attachment-only message after moderation: %v, %v", msg, err)
	}
	jobs, err := c.internal.ListStorageCleanupJobs(context.Background(), &conversationv1.ListStorageCleanupJobsRequest{})
	if err != nil || len(jobs.GetItems()) != 1 || !strings.EqualFold(jobs.GetItems()[0].GetObjectKey(), key) {
		t.Fatalf("storage cleanup queue: %v, %v", jobs, err)
	}
	if _, err := c.internal.AdminDeleteGroup(admin, &conversationv1.AdminDeleteGroupRequest{ConversationId: id}); err != nil {
		t.Fatal(err)
	}
	_, err = c.internal.AdminGetGroup(admin, &conversationv1.AdminGetGroupRequest{ConversationId: id})
	if status.Code(err) != codes.NotFound {
		t.Fatalf("deleted group: %v", err)
	}
}
