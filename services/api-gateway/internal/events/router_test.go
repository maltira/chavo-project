package events

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/maltira/chavo-project-backend/services/api-gateway/internal/hub"
)

type sent struct {
	users []string
	msg   []byte
}

type closed struct {
	key   string
	final []byte
	code  int
}

type fakeSink struct {
	sent       []sent
	watchers   []sent
	closedSIDs []closed
	closedUser []closed
}

func (s *fakeSink) SendToUsers(ids []string, msg []byte) { s.sent = append(s.sent, sent{ids, msg}) }
func (s *fakeSink) SendToWatchers(userID string, msg []byte) {
	s.watchers = append(s.watchers, sent{[]string{userID}, msg})
}
func (s *fakeSink) CloseSID(sid string, final []byte, code int, _ string) {
	s.closedSIDs = append(s.closedSIDs, closed{sid, final, code})
}
func (s *fakeSink) CloseUser(id string, final []byte, code int, _ string) {
	s.closedUser = append(s.closedUser, closed{id, final, code})
}

type fakeProfiles struct {
	deleted []string
	err     error
}

func (p *fakeProfiles) Deleted(_ context.Context, id string) error {
	if p.err != nil {
		return p.err
	}
	p.deleted = append(p.deleted, id)
	return nil
}

var now = time.Date(2026, 10, 7, 12, 0, 0, 0, time.UTC)

func newRouter() (*Router, *fakeSink, *fakeProfiles) {
	sink, profiles := &fakeSink{}, &fakeProfiles{}
	r := NewRouter(sink, nil, profiles, DefaultOptions(), zap.NewNop())
	r.now = func() time.Time { return now }
	return r, sink, profiles
}

var seq int

func event(typ string, payload any, at time.Time) []byte {
	seq++
	b, _ := json.Marshal(map[string]any{
		"event_id": fmt.Sprintf("ev-%d", seq), "event_type": typ, "occurred_at": at, "payload": payload,
	})
	return b
}

func decode(t *testing.T, msg []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(msg, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestRecipients(t *testing.T) {
	cases := []struct {
		typ     string
		payload map[string]any
		want    []string
	}{
		{TypeMessageCreated, map[string]any{"member_ids": []string{"a", "b"}, "content": "hi"}, []string{"a", "b"}},
		{TypeMessageUpdated, map[string]any{"member_ids": []string{"a"}}, []string{"a"}},
		{TypeMessageDeleted, map[string]any{"member_ids": []string{"a"}}, []string{"a"}},
		{TypeConversationCreated, map[string]any{"member_ids": []string{"a", "b"}}, []string{"a", "b"}},
		{TypeConversationUpdated, map[string]any{"member_ids": []string{"a"}}, []string{"a"}},
		{TypeConversationDeleted, map[string]any{"member_ids": []string{"a"}}, []string{"a"}},
		{TypeMemberAdded, map[string]any{"member_ids": []string{"a", "new"}}, []string{"a", "new"}},
		{TypeMemberRemoved, map[string]any{"member_ids": []string{"a", "gone"}, "user_id": "gone"}, []string{"a", "gone"}},
		{TypeJoinRequestApproved, map[string]any{"member_ids": []string{"a"}}, []string{"a"}},
		{TypeChatSettingsUpdated, map[string]any{"member_ids": []string{"me"}, "user_id": "me"}, []string{"me"}},
		{TypePinsChanged, map[string]any{"member_ids": []string{"a", "b"}}, []string{"a", "b"}},
		{TypeHistoryCleared, map[string]any{"member_ids": []string{"me"}, "conversation_id": "c1", "user_id": "me"}, []string{"me"}},
		{TypeMessageReactionUpdated, map[string]any{"member_ids": []string{"a", "b"}, "message_id": "m1", "emoji": "👍"}, []string{"a", "b"}},
		{TypeJoinRequestCreated, map[string]any{"admin_ids": []string{"adm"}, "user_id": "x"}, []string{"adm"}},
		{TypeMessageRead, map[string]any{"author_ids": []string{"a1", "a2"}, "reader_id": "r"}, []string{"a1", "a2", "r"}},
		{TypeMessageRead, map[string]any{"author_ids": []string{}, "reader_id": "r"}, []string{"r"}},
		{TypeUserBlocked, map[string]any{"blocker_id": "x", "blocked_id": "y"}, []string{"x", "y"}},
		{TypeUserUnblocked, map[string]any{"blocker_id": "x", "blocked_id": "y"}, []string{"x", "y"}},
		{TypeMessageCreated, map[string]any{"member_ids": []string{"a", "a", ""}}, []string{"a"}},
	}
	for _, c := range cases {
		t.Run(c.typ, func(t *testing.T) {
			r, sink, _ := newRouter()
			if err := r.Handle(context.Background(), event(c.typ, c.payload, now)); err != nil {
				t.Fatal(err)
			}
			if len(sink.sent) != 1 || !slices.Equal(sink.sent[0].users, c.want) {
				t.Fatalf("sent %+v, want %v", sink.sent, c.want)
			}
		})
	}
}

func TestFrameHidesRoutingFields(t *testing.T) {
	r, sink, _ := newRouter()
	payload := map[string]any{
		"conversation_id": "c", "member_ids": []string{"a"}, "admin_ids": []string{"x"}, "author_ids": []string{"y"},
		"content_enc": "c2VjcmV0", "content": "hi",
	}
	if err := r.Handle(context.Background(), event(TypeMessageCreated, payload, now)); err != nil {
		t.Fatal(err)
	}
	m := decode(t, sink.sent[0].msg)
	if m["type"] != TypeMessageCreated || m["event_id"] == "" || m["occurred_at"] == "" {
		t.Fatalf("envelope %v", m)
	}
	data := m["data"].(map[string]any)
	for _, f := range hiddenFields {
		if _, ok := data[f]; ok {
			t.Fatalf("%s leaked to client: %v", f, data)
		}
	}
	if data["conversation_id"] != "c" || data["content"] != "hi" {
		t.Fatalf("data %v", data)
	}
}

func TestSessionRevoked(t *testing.T) {
	r, sink, _ := newRouter()
	// Даже старое событие закрывает сессию: Kafka могла отставать, пока соединение было живо.
	ev := event(TypeSessionRevoked, map[string]any{"session_id": "s1", "user_id": "u", "reason": "remote_logout"}, now.Add(-time.Hour))
	if err := r.Handle(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	if len(sink.closedSIDs) != 1 || sink.closedSIDs[0].key != "s1" || sink.closedSIDs[0].code != hub.CloseSessionRevoked {
		t.Fatalf("closed %+v", sink.closedSIDs)
	}
	if m := decode(t, sink.closedSIDs[0].final); m["type"] != TypeSessionRevoked {
		t.Fatalf("final %v", m)
	}
	if len(sink.sent) != 0 || len(sink.closedUser) != 0 {
		t.Fatal("unexpected delivery")
	}
}

func TestAccountDeleted(t *testing.T) {
	r, sink, profiles := newRouter()
	ev := event(TypeAccountDeleted, map[string]any{"user_id": "u"}, now.Add(-time.Hour))

	profiles.err = errors.New("redis down")
	if err := r.Handle(context.Background(), ev); err == nil || errors.Is(err, ErrMalformed) {
		t.Fatalf("expected retryable error, got %v", err)
	}
	if len(sink.closedUser) != 0 {
		t.Fatal("connections closed before profile cache cleared")
	}

	// Неудачная попытка не запоминается: повтор того же события проходит.
	profiles.err = nil
	if err := r.Handle(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(profiles.deleted, []string{"u"}) || len(sink.closedUser) != 1 || sink.closedUser[0].key != "u" {
		t.Fatalf("deleted %v closed %+v", profiles.deleted, sink.closedUser)
	}
	if len(sink.watchers) != 1 || !slices.Equal(sink.watchers[0].users, []string{"u"}) {
		t.Fatalf("watchers must be notified on account deletion: %+v", sink.watchers)
	}
}

func TestStaleEventsSkipped(t *testing.T) {
	r, sink, _ := newRouter()
	payload := map[string]any{"member_ids": []string{"a"}}
	if err := r.Handle(context.Background(), event(TypeMessageCreated, payload, now.Add(-2*time.Minute))); err != nil {
		t.Fatal(err)
	}
	if err := r.Handle(context.Background(), event(TypeMessageCreated, payload, now.Add(-30*time.Second))); err != nil {
		t.Fatal(err)
	}
	if len(sink.sent) != 1 {
		t.Fatalf("sent %d, want only the fresh event", len(sink.sent))
	}
}

func TestDuplicateDeliveredOnce(t *testing.T) {
	r, sink, _ := newRouter()
	ev := event(TypeMessageCreated, map[string]any{"member_ids": []string{"a"}}, now)
	for range 3 {
		if err := r.Handle(context.Background(), ev); err != nil {
			t.Fatal(err)
		}
	}
	if len(sink.sent) != 1 {
		t.Fatalf("sent %d times", len(sink.sent))
	}
}

func TestMalformedAndUnknown(t *testing.T) {
	r, sink, _ := newRouter()
	for _, raw := range []string{
		`not json`,
		`{"event_type":"message.created","payload":{}}`,
		`{"event_id":"x","event_type":"message.created"}`,
		`{"event_id":"y","event_type":"message.created","payload":[1]}`,
		`{"event_id":"z","event_type":"message.created","payload":{"member_ids":["a"]}}`, // нет occurred_at
		`{"event_id":"w","event_type":"session.revoked","occurred_at":"2026-10-07T12:00:00Z","payload":{}}`,
	} {
		if err := r.Handle(context.Background(), []byte(raw)); !errors.Is(err, ErrMalformed) {
			t.Fatalf("%s: %v", raw, err)
		}
	}
	if err := r.Handle(context.Background(), event("user.online", map[string]any{"user_id": "a"}, now)); err != nil {
		t.Fatal(err)
	}
	if len(sink.sent)+len(sink.closedSIDs)+len(sink.closedUser) != 0 {
		t.Fatal("unexpected delivery")
	}
}

func TestDedupEviction(t *testing.T) {
	d := newDedup(time.Minute, 2)
	d.add("a", now)
	d.add("b", now)
	d.add("c", now)
	if d.has("a", now) || !d.has("b", now) || !d.has("c", now) {
		t.Fatal("size limit not applied")
	}
	if d.has("b", now.Add(time.Minute)) {
		t.Fatal("ttl not applied")
	}
}

type fakePresence struct{ pairs [][2]string }

func (p *fakePresence) DirectCreated(_ context.Context, a, b string) {
	p.pairs = append(p.pairs, [2]string{a, b})
}

func TestDirectCreatedWatchesPeers(t *testing.T) {
	sink, pres := &fakeSink{}, &fakePresence{}
	r := NewRouter(sink, pres, &fakeProfiles{}, DefaultOptions(), zap.NewNop())
	r.now = func() time.Time { return now }

	// Даже устаревшее событие связывает собеседников: доставка пропускается, наблюдение — нет.
	direct := map[string]any{"conversation_type": "direct", "member_ids": []string{"a", "b"}}
	if err := r.Handle(context.Background(), event(TypeConversationCreated, direct, now.Add(-time.Hour))); err != nil {
		t.Fatal(err)
	}
	group := map[string]any{"conversation_type": "group", "member_ids": []string{"a", "b"}}
	if err := r.Handle(context.Background(), event(TypeConversationCreated, group, now)); err != nil {
		t.Fatal(err)
	}
	if len(pres.pairs) != 1 || pres.pairs[0] != [2]string{"a", "b"} {
		t.Fatalf("pairs %v", pres.pairs)
	}
	if len(sink.sent) != 1 {
		t.Fatalf("sent %d, want only the fresh group event", len(sink.sent))
	}
}

type fakeMembershipCache struct{ invalidated []string }

func (c *fakeMembershipCache) Invalidate(id string) { c.invalidated = append(c.invalidated, id) }

func TestMembershipCacheInvalidated(t *testing.T) {
	r, _, _ := newRouter()
	cache := &fakeMembershipCache{}
	r.SetMembershipCache(cache)

	for _, typ := range []string{TypeMemberAdded, TypeMemberRemoved, TypeConversationDeleted} {
		payload := map[string]any{"conversation_id": "c-" + typ, "member_ids": []string{"a"}}
		if err := r.Handle(context.Background(), event(typ, payload, now)); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"c-" + TypeMemberAdded, "c-" + TypeMemberRemoved, "c-" + TypeConversationDeleted}
	if !slices.Equal(cache.invalidated, want) {
		t.Fatalf("invalidated %v, want %v", cache.invalidated, want)
	}
}

type fakeSessions struct {
	revoked []string
	err     error
}

func (s *fakeSessions) Revoke(_ context.Context, ids ...string) error {
	if s.err != nil {
		return s.err
	}
	s.revoked = append(s.revoked, ids...)
	return nil
}

func TestRouterRevokesRedisSessionsOnAuthEvents(t *testing.T) {
	sink, profiles, sessions := &fakeSink{}, &fakeProfiles{}, &fakeSessions{}
	r := NewRouter(sink, nil, profiles, DefaultOptions(), zap.NewNop()).WithSessions(sessions)
	r.now = func() time.Time { return now }

	// при сбое Redis событие session.revoked возвращает retryable-ошибку, затем проходит повторно
	evRevoked := event(TypeSessionRevoked, map[string]any{"session_id": "s1", "user_id": "u", "reason": "logout"}, now)
	sessions.err = errors.New("redis down")
	if err := r.Handle(context.Background(), evRevoked); err == nil || errors.Is(err, ErrMalformed) {
		t.Fatalf("expected retryable error on session.revoked, got %v", err)
	}
	sessions.err = nil
	if err := r.Handle(context.Background(), evRevoked); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(sessions.revoked, []string{"s1"}) {
		t.Fatalf("revoked = %v, want [s1]", sessions.revoked)
	}

	// при user.account_deleted удаляются все session_ids, но наружу в WS-кадр они не попадают
	evDeleted := event(TypeAccountDeleted, map[string]any{"user_id": "u", "session_ids": []string{"s2", "s3"}}, now)
	sessions.err = errors.New("redis down")
	if err := r.Handle(context.Background(), evDeleted); err == nil || errors.Is(err, ErrMalformed) {
		t.Fatalf("expected retryable error on account_deleted, got %v", err)
	}
	sessions.err = nil
	if err := r.Handle(context.Background(), evDeleted); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(sessions.revoked, []string{"s1", "s2", "s3"}) {
		t.Fatalf("revoked = %v, want [s1 s2 s3]", sessions.revoked)
	}
	frame := decode(t, sink.closedUser[0].final)
	data := frame["data"].(map[string]any)
	if _, leaked := data["session_ids"]; leaked {
		t.Fatalf("session_ids leaked to WS client: %v", data)
	}
}

type fakeImageSigner struct{}

func (fakeImageSigner) ProxyImageURL(raw string) string {
	return "/api/link-preview/image?proxied=" + raw
}

func TestRouterProxiesLinkPreviewImageInWSEvents(t *testing.T) {
	sink, profiles := &fakeSink{}, &fakeProfiles{}
	r := NewRouter(sink, nil, profiles, DefaultOptions(), zap.NewNop()).WithImageProxy(fakeImageSigner{})
	r.now = func() time.Time { return now }

	ev := event(TypeMessageCreated, map[string]any{
		"conversation_id": "c1",
		"message_id":      "m1",
		"member_ids":      []string{"u1"},
		"link_preview": map[string]any{
			"url":       "https://example.com",
			"title":     "Example",
			"image_url": "https://cdn.example.com/og.png",
		},
	}, now)
	if err := r.Handle(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	frame := decode(t, sink.sent[0].msg)
	data := frame["data"].(map[string]any)
	lp := data["link_preview"].(map[string]any)
	if lp["image_url"] != "/api/link-preview/image?proxied=https://cdn.example.com/og.png" {
		t.Fatalf("WS image_url not proxied: %v", lp["image_url"])
	}

	// без signer внешняя картинка вырезается, чтобы IP получателя не утёк
	rNoSigner, sink2, _ := newRouter()
	if err := rNoSigner.Handle(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	frame2 := decode(t, sink2.sent[0].msg)
	lp2 := frame2["data"].(map[string]any)["link_preview"].(map[string]any)
	if _, leaked := lp2["image_url"]; leaked {
		t.Fatalf("external image_url leaked without signer: %v", lp2)
	}
}

type fakeAttachmentSigner struct{}

func (fakeAttachmentSigner) AttachmentURL(id, variant string, download bool) string {
	url := "/api/media/attachments/" + id + "?sig=ok"
	if variant != "" {
		url += "&variant=" + variant
	}
	if download {
		url += "&download=1"
	}
	return url
}

func TestRouterSignsAttachmentsAndStripsStorageKeys(t *testing.T) {
	sink, profiles := &fakeSink{}, &fakeProfiles{}
	r := NewRouter(sink, nil, profiles, DefaultOptions(), zap.NewNop()).WithAttachmentSigner(fakeAttachmentSigner{})
	r.now = func() time.Time { return now }

	ev := event(TypeMessageCreated, map[string]any{
		"conversation_id": "c1",
		"message_id":      "m1",
		"member_ids":      []string{"u1"},
		"attachments": []map[string]any{
			{
				"id":         "att-img",
				"kind":       "image",
				"object_key": "attachments/secret.jpg",
				"thumb_key":  "attachments/secret_t.jpg",
				"file_name":  "photo.jpg",
				"mime_type":  "image/jpeg",
				"size_bytes": 1234,
				"width":      800,
				"height":     600,
			},
			{
				"id":         "att-file",
				"kind":       "file",
				"object_key": "attachments/secret.pdf",
				"file_name":  "doc.pdf",
				"mime_type":  "application/pdf",
				"size_bytes": 4321,
			},
		},
	}, now)
	if err := r.Handle(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	frame := decode(t, sink.sent[0].msg)
	data := frame["data"].(map[string]any)
	atts := data["attachments"].([]any)
	if len(atts) != 2 {
		t.Fatalf("got %d attachments, want 2", len(atts))
	}
	img := atts[0].(map[string]any)
	if _, leaked := img["object_key"]; leaked {
		t.Fatalf("object_key leaked to WS client: %v", img)
	}
	if _, leaked := img["thumb_key"]; leaked {
		t.Fatalf("thumb_key leaked to WS client: %v", img)
	}
	if img["url"] != "/api/media/attachments/att-img?sig=ok" {
		t.Fatalf("unexpected image url: %v", img["url"])
	}
	if img["thumb_url"] != "/api/media/attachments/att-img?sig=ok&variant=thumb" {
		t.Fatalf("unexpected image thumb_url: %v", img["thumb_url"])
	}
	if img["download_url"] != "/api/media/attachments/att-img?sig=ok&download=1" {
		t.Fatalf("unexpected image download_url: %v", img["download_url"])
	}
	doc := atts[1].(map[string]any)
	if _, leaked := doc["object_key"]; leaked {
		t.Fatalf("object_key leaked on file: %v", doc)
	}
	if _, hasThumb := doc["thumb_url"]; hasThumb {
		t.Fatalf("unexpected thumb_url on file: %v", doc)
	}
	if doc["download_url"] != "/api/media/attachments/att-file?sig=ok&download=1" {
		t.Fatalf("unexpected file download_url: %v", doc["download_url"])
	}
}
