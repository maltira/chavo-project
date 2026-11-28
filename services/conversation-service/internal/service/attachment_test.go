package service_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/maltira/chavo-project-backend/proto/media"
	"github.com/maltira/chavo-project-backend/services/conversation-service/internal/apperror"
	"github.com/maltira/chavo-project-backend/services/conversation-service/internal/service"
)

func createPhotoAtt(t *testing.T, e *env, uploader uuid.UUID, name string) uuid.UUID {
	t.Helper()
	obj, thumb, err := media.NewAttachmentImageKeys()
	if err != nil {
		t.Fatal(err)
	}
	w, h := 1200, 800
	att, err := e.msgs.CreateAttachment(context.Background(), uploader, service.CreateAttachmentInput{
		Kind:      media.AttachmentKindImage,
		ObjectKey: obj,
		ThumbKey:  &thumb,
		FileName:  name,
		MimeType:  "image/jpeg",
		SizeBytes: 54321,
		Width:     &w,
		Height:    &h,
	})
	if err != nil {
		t.Fatalf("create attachment: %v", err)
	}
	return att.ID
}

func TestAttachmentsSendAlbumEditForwardAndAccess(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	alice, bob, outsider := uuid.New(), uuid.New(), uuid.New()

	// загрузка и доступ до отправки: видит только владелец
	a1 := createPhotoAtt(t, e, alice, "first.jpg")
	a2 := createPhotoAtt(t, e, alice, "second.jpg")
	if _, err := e.msgs.GetAttachment(ctx, alice, a1); err != nil {
		t.Fatalf("owner get pending: %v", err)
	}
	if _, err := e.msgs.GetAttachment(ctx, bob, a1); !errors.Is(err, apperror.ErrNotFound) {
		t.Fatalf("other user must not see pending: %v", err)
	}

	// удаление pending-вложения до отправки
	pendingDel := createPhotoAtt(t, e, alice, "cancel.jpg")
	if _, _, err := e.msgs.DeletePendingAttachment(ctx, bob, pendingDel); !errors.Is(err, apperror.ErrNotFound) {
		t.Fatalf("foreign delete pending: %v", err)
	}
	if obj, thumb, err := e.msgs.DeletePendingAttachment(ctx, alice, pendingDel); err != nil || obj == "" || thumb == nil {
		t.Fatalf("delete pending: %q %v %v", obj, thumb, err)
	}

	// отправка альбома без подписи (пустой текст допустим при наличии вложений)
	msg, err := e.msgs.Send(ctx, alice, service.SendMessageInput{
		RecipientID:   &bob,
		Content:       "",
		AttachmentIDs: []uuid.UUID{a1, a2},
	})
	if err != nil {
		t.Fatalf("send album: %v", err)
	}
	if msg.Content == nil || *msg.Content != "" || len(msg.Attachments) != 2 || msg.Attachments[0].FileName != "first.jpg" || msg.Attachments[1].FileName != "second.jpg" {
		t.Fatalf("sent album: %+v", msg)
	}

	// повторная привязка того же вложения запрещена
	if _, err := e.msgs.Send(ctx, alice, service.SendMessageInput{
		ConversationID: &msg.ConversationID,
		AttachmentIDs:  []uuid.UUID{a1},
	}); !errors.Is(err, apperror.ErrIncorrectData) {
		t.Fatalf("rebind must fail: %v", err)
	}

	// доступ после отправки: собеседник видит, посторонний - нет
	if got, err := e.msgs.GetAttachment(ctx, bob, a1); err != nil || got.FileName != "first.jpg" {
		t.Fatalf("peer get attachment: %+v %v", got, err)
	}
	if _, err := e.msgs.GetAttachment(ctx, outsider, a1); !errors.Is(err, apperror.ErrNotFound) {
		t.Fatalf("outsider get attachment: %v", err)
	}

	// вложения приходят в ListPage, Get и в LastMessage списка чатов
	page, err := e.msgs.ListPage(ctx, bob, msg.ConversationID, service.ListMessagesQuery{Limit: 10})
	if err != nil || len(page.Items) != 1 || len(page.Items[0].Attachments) != 2 {
		t.Fatalf("list page attachments: %+v %v", page, err)
	}
	list, err := e.convs.List(ctx, bob, false, 10, 0)
	if err != nil || len(list) != 1 || list[0].LastMessage == nil || len(list[0].LastMessage.Attachments) != 2 {
		t.Fatalf("summary last_message attachments: %+v %v", list, err)
	}

	// редактирование подписи: можно добавить текст и снова очистить до пустого
	edited, err := e.msgs.Edit(ctx, alice, msg.ID, "Отпуск 2026", nil)
	if err != nil || *edited.Content != "Отпуск 2026" || len(edited.Attachments) != 2 {
		t.Fatalf("edit caption: %+v %v", edited, err)
	}
	cleared, err := e.msgs.Edit(ctx, alice, msg.ID, "", nil)
	if err != nil || *cleared.Content != "" || len(cleared.Attachments) != 2 {
		t.Fatalf("clear caption on attachment message: %+v %v", cleared, err)
	}

	// пересылка копирует вложения независимо от оригинала
	fwd, err := e.msgs.Forward(ctx, bob, service.ForwardInput{
		MessageIDs: []uuid.UUID{msg.ID},
		ToSaved:    true,
	})
	if err != nil || len(fwd) != 1 || len(fwd[0].Messages) != 1 || len(fwd[0].Messages[0].Attachments) != 2 {
		t.Fatalf("forward attachments: %+v %v", fwd, err)
	}
	fwdAttID := fwd[0].Messages[0].Attachments[0].ID
	if fwdAttID == a1 {
		t.Fatal("forwarded attachment must have its own id")
	}

	// удаление оригинала скрывает его вложения, но копия в «Избранном» остаётся доступной
	if err := e.msgs.Delete(ctx, alice, msg.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.msgs.GetAttachment(ctx, bob, a1); !errors.Is(err, apperror.ErrNotFound) {
		t.Fatalf("deleted message attachment must be hidden: %v", err)
	}
	if _, err := e.msgs.GetAttachmentInternal(ctx, a1); !errors.Is(err, apperror.ErrNotFound) {
		t.Fatalf("deleted message internal attachment must be hidden: %v", err)
	}
	if _, err := e.msgs.GetAttachment(ctx, bob, fwdAttID); err != nil {
		t.Fatalf("forwarded attachment must remain accessible: %v", err)
	}
}

func TestAttachmentsLimitExceeded(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	alice, bob := uuid.New(), uuid.New()
	ids := make([]uuid.UUID, 0, media.MaxAttachmentsPerMessage+1)
	for range media.MaxAttachmentsPerMessage + 1 {
		ids = append(ids, createPhotoAtt(t, e, alice, "p.jpg"))
	}
	if _, err := e.msgs.Send(ctx, alice, service.SendMessageInput{
		RecipientID:   &bob,
		AttachmentIDs: ids,
	}); !errors.Is(err, apperror.ErrIncorrectData) {
		t.Fatalf("expected ErrIncorrectData over limit, got %v", err)
	}
}
