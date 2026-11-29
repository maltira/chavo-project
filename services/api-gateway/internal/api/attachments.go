package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	conversationv1 "github.com/maltira/chavo-project-backend/proto/gen/go/conversation/v1"
	pmedia "github.com/maltira/chavo-project-backend/proto/media"
	"github.com/maltira/chavo-project-backend/services/api-gateway/internal/auth"
	"github.com/maltira/chavo-project-backend/services/api-gateway/internal/httpx"
	"github.com/maltira/chavo-project-backend/services/api-gateway/internal/media"
	"github.com/maltira/chavo-project-backend/services/api-gateway/internal/reqctx"
)

const (
	reasonAttachmentInvalid   = "ATTACHMENT_INVALID"
	reasonAttachmentForbidden = "ATTACHMENT_TYPE_FORBIDDEN"

	maxAttachmentBodyBytes = 26 << 20 // 25 МиБ файл + multipart-заголовки
	maxAttachmentServed    = 26 << 20
)

type attachmentJSON struct {
	ID          string  `json:"id"`
	Kind        string  `json:"kind"`
	FileName    string  `json:"file_name"`
	MimeType    string  `json:"mime_type"`
	SizeBytes   int64   `json:"size_bytes"`
	Width       *int32  `json:"width,omitempty"`
	Height      *int32  `json:"height,omitempty"`
	BlurData    string  `json:"blur_data,omitempty"`
	IsSpoiler   bool    `json:"is_spoiler,omitempty"`
	DurationMs  *int32  `json:"duration_ms,omitempty"`
	Waveform    []int32 `json:"waveform,omitempty"`
	URL         string  `json:"url"`
	ThumbURL    string  `json:"thumb_url,omitempty"`
	DownloadURL string  `json:"download_url"`
}

func (h *Handler) toAttachment(a *conversationv1.MessageAttachment) attachmentJSON {
	out := attachmentJSON{
		ID:         a.GetId(),
		Kind:       a.GetKind(),
		FileName:   a.GetFileName(),
		MimeType:   a.GetMimeType(),
		SizeBytes:  a.GetSizeBytes(),
		Width:      a.Width,
		Height:     a.Height,
		BlurData:   a.GetBlurData(),
		IsSpoiler:  a.GetIsSpoiler(),
		DurationMs: a.DurationMs,
		Waveform:   a.GetWaveform(),
	}
	if h.attachmentSigner != nil {
		out.URL = h.attachmentSigner.AttachmentURL(out.ID, "", false)
		out.DownloadURL = h.attachmentSigner.AttachmentURL(out.ID, "", true)
		if a.ThumbKey != nil && *a.ThumbKey != "" {
			out.ThumbURL = h.attachmentSigner.AttachmentURL(out.ID, "thumb", false)
		}
	} else {
		base := "/api/media/attachments/" + url.PathEscape(out.ID)
		out.URL = base
		out.DownloadURL = base + "?download=1"
		if a.ThumbKey != nil && *a.ThumbKey != "" {
			out.ThumbURL = base + "?variant=thumb"
		}
	}
	return out
}

func (h *Handler) toAttachments(in []*conversationv1.MessageAttachment) []attachmentJSON {
	if len(in) == 0 {
		return nil
	}
	out := make([]attachmentJSON, len(in))
	for i, a := range in {
		out[i] = h.toAttachment(a)
	}
	return out
}

func parseWaveform(raw string) ([]int32, error) {
	var vals []int32
	if strings.HasPrefix(raw, "[") {
		if err := json.Unmarshal([]byte(raw), &vals); err != nil {
			return nil, err
		}
	} else {
		for _, part := range strings.Split(raw, ",") {
			p := strings.TrimSpace(part)
			if p == "" {
				continue
			}
			n, err := strconv.Atoi(p)
			if err != nil {
				return nil, err
			}
			vals = append(vals, int32(n))
		}
	}
	if len(vals) > pmedia.MaxVoiceWaveformSamples {
		return nil, errors.New("waveform too long")
	}
	for i, v := range vals {
		if v < 0 {
			vals[i] = 0
		} else if v > 100 {
			vals[i] = 100
		}
	}
	return vals, nil
}

func (h *Handler) dropAttachmentKeys(keys ...string) {
	ctx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
	defer cancel()
	for _, k := range keys {
		if k == "" || !pmedia.ValidAttachmentKey(k) {
			continue
		}
		if err := h.media.Delete(ctx, k); err != nil {
			h.log.Warn("Attachment object left in storage", zap.String("key", k), zap.Error(err))
		}
	}
}

// uploadAttachment: POST /api/media/attachments - загрузка фото или документа в MinIO и регистрация pending-вложения
func (h *Handler) uploadAttachment(c *gin.Context) {
	mr, err := c.Request.MultipartReader()
	if err != nil {
		httpx.Abort(c, http.StatusBadRequest, "Ожидается файл в поле file (multipart/form-data)", httpx.ReasonInvalidRequest)
		return
	}

	var (
		data           []byte
		fileName       string
		reqKind        string
		rawDurationMs  string
		rawWaveform    string
	)
	for parts := 0; parts < maxUploadParts; parts++ {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			abortReadError(c, err)
			return
		}
		switch part.FormName() {
		case "kind":
			raw, rerr := io.ReadAll(io.LimitReader(part, 32))
			_ = part.Close()
			if rerr != nil {
				abortReadError(c, rerr)
				return
			}
			reqKind = strings.TrimSpace(string(raw))
		case "duration_ms":
			raw, rerr := io.ReadAll(io.LimitReader(part, 32))
			_ = part.Close()
			if rerr != nil {
				abortReadError(c, rerr)
				return
			}
			rawDurationMs = strings.TrimSpace(string(raw))
		case "waveform":
			raw, rerr := io.ReadAll(io.LimitReader(part, 2048))
			_ = part.Close()
			if rerr != nil {
				abortReadError(c, rerr)
				return
			}
			rawWaveform = strings.TrimSpace(string(raw))
		case "file":
			fileName = part.FileName()
			raw, rerr := io.ReadAll(io.LimitReader(part, media.MaxAttachmentFileBytes+1))
			_ = part.Close()
			if rerr != nil {
				abortReadError(c, rerr)
				return
			}
			data = raw
		default:
			_, rerr := io.Copy(io.Discard, part)
			_ = part.Close()
			if rerr != nil {
				abortReadError(c, rerr)
				return
			}
		}
	}
	if len(data) == 0 {
		httpx.Abort(c, http.StatusBadRequest, "Ожидается файл в поле file (multipart/form-data)", httpx.ReasonInvalidRequest)
		return
	}
	if len(data) > media.MaxAttachmentFileBytes {
		httpx.Abort(c, http.StatusRequestEntityTooLarge, "Файл слишком большой (максимум 25 МБ)", httpx.ReasonTooLarge)
		return
	}

	kind := reqKind
	if kind == "" {
		if len(data) <= media.MaxAttachmentImageBytes && media.IsSupportedImage(data) {
			kind = pmedia.AttachmentKindImage
		} else {
			kind = pmedia.AttachmentKindFile
		}
	}
	if !pmedia.ValidAttachmentKind(kind) {
		httpx.Abort(c, http.StatusBadRequest, "Неизвестный тип вложения", reasonAttachmentInvalid)
		return
	}

	cleanName := pmedia.SanitizeFileName(fileName)
	ctx := c.Request.Context()

	var (
		objKey     string
		thumbKey   *string
		blurData   *string
		mimeType   string
		size       int64
		width      *int32
		height     *int32
		durationMs *int32
		waveform   []int32
	)

	if rawDurationMs != "" {
		v, perr := strconv.Atoi(rawDurationMs)
		maxDur := pmedia.MaxVoiceDurationMs
		if kind == pmedia.AttachmentKindVideoNote {
			maxDur = pmedia.MaxVideoNoteDurationMs
		}
		if perr != nil || v < 0 || v > maxDur {
			httpx.Abort(c, http.StatusBadRequest, "Некорректная длительность записи", reasonAttachmentInvalid)
			return
		}
		d := int32(v)
		durationMs = &d
	}
	if rawWaveform != "" {
		wf, werr := parseWaveform(rawWaveform)
		if werr != nil {
			httpx.Abort(c, http.StatusBadRequest, "Некорректная осциллограмма", reasonAttachmentInvalid)
			return
		}
		waveform = wf
	}

	switch kind {
	case pmedia.AttachmentKindImage:
		proc, err := media.ProcessAttachmentImage(data)
		switch {
		case errors.Is(err, media.ErrFileTooLarge):
			httpx.Abort(c, http.StatusRequestEntityTooLarge, "Фото слишком большое (максимум 10 МБ)", httpx.ReasonTooLarge)
			return
		case errors.Is(err, media.ErrUnsupportedType):
			httpx.Abort(c, http.StatusUnsupportedMediaType, "Для фото поддерживаются JPEG, PNG, GIF и WebP", reasonAttachmentForbidden)
			return
		case errors.Is(err, media.ErrInvalidImage):
			httpx.Abort(c, http.StatusBadRequest, "Не удалось прочитать фото: файл повреждён или слишком большой", reasonAttachmentInvalid)
			return
		case err != nil:
			h.log.Error("Attachment image encoding failed", zap.Error(err))
			httpx.Internal(c)
			return
		}
		var tKey string
		objKey, tKey, err = pmedia.NewAttachmentImageKeys()
		if err != nil {
			h.log.Error("Attachment key generation failed", zap.Error(err))
			httpx.Internal(c)
			return
		}
		if err = h.media.Put(ctx, tKey, proc.Thumb, "image/jpeg"); err != nil {
			h.log.Error("Attachment thumb upload failed", zap.Error(err))
			httpx.Unavailable(c)
			return
		}
		if err = h.media.Put(ctx, objKey, proc.Full, "image/jpeg"); err != nil {
			h.log.Error("Attachment image upload failed", zap.Error(err))
			h.dropAttachmentKeys(tKey)
			httpx.Unavailable(c)
			return
		}
		thumbKey = &tKey
		if proc.BlurData != "" {
			bd := proc.BlurData
			blurData = &bd
		}
		mimeType = "image/jpeg"
		size = int64(len(proc.Full))
		w, ht := int32(proc.Width), int32(proc.Height)
		width, height = &w, &ht
		if !strings.HasSuffix(strings.ToLower(cleanName), ".jpg") && !strings.HasSuffix(strings.ToLower(cleanName), ".jpeg") {
			cleanName = cleanName + ".jpg"
		}
	case pmedia.AttachmentKindVoice:
		var err error
		mimeType, err = media.ValidateAttachmentVoice(data, cleanName)
		switch {
		case errors.Is(err, media.ErrFileTooLarge):
			httpx.Abort(c, http.StatusRequestEntityTooLarge, "Голосовое сообщение слишком большое (максимум 10 МБ)", httpx.ReasonTooLarge)
			return
		case errors.Is(err, media.ErrUnsupportedType), errors.Is(err, media.ErrForbiddenFileType):
			httpx.Abort(c, http.StatusUnsupportedMediaType, "Неподдерживаемый формат голосового сообщения", reasonAttachmentForbidden)
			return
		case err != nil:
			httpx.Abort(c, http.StatusBadRequest, "Некорректное голосовое сообщение", reasonAttachmentInvalid)
			return
		}
		objKey, err = pmedia.NewAttachmentFileKey()
		if err != nil {
			h.log.Error("Attachment key generation failed", zap.Error(err))
			httpx.Internal(c)
			return
		}
		if err = h.media.Put(ctx, objKey, data, mimeType); err != nil {
			h.log.Error("Attachment voice upload failed", zap.Error(err))
			httpx.Unavailable(c)
			return
		}
		size = int64(len(data))
	case pmedia.AttachmentKindVideoNote:
		var err error
		mimeType, err = media.ValidateAttachmentVideoNote(data, cleanName)
		switch {
		case errors.Is(err, media.ErrFileTooLarge):
			httpx.Abort(c, http.StatusRequestEntityTooLarge, "Видеокружок слишком большой (максимум 15 МБ)", httpx.ReasonTooLarge)
			return
		case errors.Is(err, media.ErrUnsupportedType), errors.Is(err, media.ErrForbiddenFileType):
			httpx.Abort(c, http.StatusUnsupportedMediaType, "Неподдерживаемый формат видеокружка", reasonAttachmentForbidden)
			return
		case err != nil:
			httpx.Abort(c, http.StatusBadRequest, "Некорректный видеокружок", reasonAttachmentInvalid)
			return
		}
		objKey, err = pmedia.NewAttachmentFileKey()
		if err != nil {
			h.log.Error("Attachment key generation failed", zap.Error(err))
			httpx.Internal(c)
			return
		}
		if err = h.media.Put(ctx, objKey, data, mimeType); err != nil {
			h.log.Error("Attachment video note upload failed", zap.Error(err))
			httpx.Unavailable(c)
			return
		}
		size = int64(len(data))
	default:
		var err error
		mimeType, err = media.ValidateAttachmentFile(data, cleanName)
		switch {
		case errors.Is(err, media.ErrFileTooLarge):
			httpx.Abort(c, http.StatusRequestEntityTooLarge, "Файл слишком большой (максимум 25 МБ)", httpx.ReasonTooLarge)
			return
		case errors.Is(err, media.ErrForbiddenFileType):
			httpx.Abort(c, http.StatusUnsupportedMediaType, "Этот тип файла нельзя отправить из соображений безопасности", reasonAttachmentForbidden)
			return
		case err != nil:
			httpx.Abort(c, http.StatusBadRequest, "Некорректный файл", reasonAttachmentInvalid)
			return
		}
		objKey, err = pmedia.NewAttachmentFileKey()
		if err != nil {
			h.log.Error("Attachment key generation failed", zap.Error(err))
			httpx.Internal(c)
			return
		}
		if err = h.media.Put(ctx, objKey, data, "application/octet-stream"); err != nil {
			h.log.Error("Attachment file upload failed", zap.Error(err))
			httpx.Unavailable(c)
			return
		}
		size = int64(len(data))
	}

	resp, err := h.conversations.CreateAttachment(ctx, &conversationv1.CreateAttachmentRequest{
		Kind:       kind,
		ObjectKey:  objKey,
		ThumbKey:   thumbKey,
		FileName:   cleanName,
		MimeType:   mimeType,
		SizeBytes:  size,
		Width:      width,
		Height:     height,
		BlurData:   blurData,
		DurationMs: durationMs,
		Waveform:   waveform,
	})
	if err != nil {
		if thumbKey != nil {
			h.dropAttachmentKeys(objKey, *thumbKey)
		} else {
			h.dropAttachmentKeys(objKey)
		}
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusCreated, h.toAttachment(resp.GetAttachment()))
}

// deletePendingAttachment: DELETE /api/media/attachments/:id - убрать не отправленное вложение
func (h *Handler) deletePendingAttachment(c *gin.Context) {
	resp, err := h.conversations.DeletePendingAttachment(c.Request.Context(), &conversationv1.DeletePendingAttachmentRequest{
		AttachmentId: c.Param("id"),
	})
	if err != nil {
		h.fail(c, err)
		return
	}
	h.dropAttachmentKeys(resp.GetObjectKey(), resp.GetThumbKey())
	httpx.Success(c, http.StatusOK, "Вложение удалено")
}

// serveAttachment: GET /api/media/attachments/:id - приватная отдача вложения по подписанному URL или Bearer-токену
func (h *Handler) serveAttachment(c *gin.Context) {
	if h.media == nil {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	id := c.Param("id")
	variant := c.Query("variant")
	if variant != "" && variant != "thumb" {
		c.AbortWithStatus(http.StatusBadRequest)
		return
	}
	forceDownload := c.Query("download") == "1"

	var att *conversationv1.MessageAttachment
	if sig := c.Query("sig"); sig != "" {
		if !h.attachmentSigner.Verify(id, variant, c.Query("exp"), sig) {
			c.AbortWithStatus(http.StatusForbidden)
			return
		}
		if h.conversationsInternal == nil {
			c.AbortWithStatus(http.StatusServiceUnavailable)
			return
		}
		resp, err := h.conversationsInternal.GetAttachmentInternal(c.Request.Context(), &conversationv1.GetAttachmentInternalRequest{
			AttachmentId: id,
		})
		if err != nil {
			h.fail(c, err)
			return
		}
		att = resp.GetAttachment()
	} else {
		if h.verifier == nil {
			httpx.Unauthorized(c)
			return
		}
		uid, sid, err := h.verifier.Verify(c.Request.Context(), c.GetHeader("Authorization"))
		if errors.Is(err, auth.ErrUnauthorized) {
			httpx.Unauthorized(c)
			return
		}
		if err != nil {
			httpx.Unavailable(c)
			return
		}
		info := reqctx.From(c.Request.Context())
		info.UserID, info.SessionID = uid, sid
		resp, err := h.conversations.GetAttachment(c.Request.Context(), &conversationv1.GetAttachmentRequest{
			AttachmentId: id,
		})
		if err != nil {
			h.fail(c, err)
			return
		}
		att = resp.GetAttachment()
	}

	if att == nil {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	key := att.GetObjectKey()
	if variant == "thumb" && att.ThumbKey != nil && *att.ThumbKey != "" {
		key = *att.ThumbKey
	}
	if !pmedia.ValidAttachmentKey(key) {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}

	var (
		body          io.ReadCloser
		statusCode    = http.StatusOK
		contentLength int64
		contentRange  string
	)
	rangeHeader := strings.TrimSpace(c.GetHeader("Range"))
	type rangeGetter interface {
		GetRange(ctx context.Context, key, rangeHeader string) (*media.RangeObject, error)
	}
	isStreamable := strings.HasPrefix(att.GetMimeType(), "video/") ||
		strings.HasPrefix(att.GetMimeType(), "audio/") ||
		att.GetKind() == pmedia.AttachmentKindVoice ||
		att.GetKind() == pmedia.AttachmentKindVideoNote
	if rg, ok := h.media.(rangeGetter); ok && (rangeHeader != "" || isStreamable) {
		obj, rerr := rg.GetRange(c.Request.Context(), key, rangeHeader)
		if errors.Is(rerr, media.ErrNotFound) {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
		if rerr != nil {
			h.log.Error("Attachment range read from storage failed", zap.Error(rerr))
			c.AbortWithStatus(http.StatusServiceUnavailable)
			return
		}
		if obj.StatusCode == http.StatusRequestedRangeNotSatisfiable {
			if obj.ContentRange != "" {
				c.Header("Content-Range", obj.ContentRange)
			}
			c.AbortWithStatus(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		body = obj.Body
		statusCode = obj.StatusCode
		contentLength = obj.ContentLength
		contentRange = obj.ContentRange
	} else {
		var gerr error
		body, gerr = h.media.Get(c.Request.Context(), key)
		if errors.Is(gerr, media.ErrNotFound) {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
		if gerr != nil {
			h.log.Error("Attachment read from storage failed", zap.Error(gerr))
			c.AbortWithStatus(http.StatusServiceUnavailable)
			return
		}
		if sized, ok := body.(interface{ Size() int64 }); ok && sized.Size() > 0 {
			contentLength = sized.Size()
		} else if variant != "thumb" && att.GetSizeBytes() > 0 {
			contentLength = att.GetSizeBytes()
		}
	}
	defer func() { _ = body.Close() }()

	hdr := c.Writer.Header()
	hdr.Set("X-Content-Type-Options", "nosniff")
	hdr.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	hdr.Set("Cross-Origin-Resource-Policy", "same-origin")
	hdr.Set("Cache-Control", "private, max-age=3600")
	hdr.Set("Accept-Ranges", "bytes")
	if contentRange != "" {
		hdr.Set("Content-Range", contentRange)
	}
	if contentLength > 0 && contentLength <= maxAttachmentServed {
		hdr.Set("Content-Length", strconv.FormatInt(contentLength, 10))
	}

	safeName := pmedia.SanitizeFileName(att.GetFileName())
	encodedName := url.PathEscape(safeName)
	if att.GetKind() == pmedia.AttachmentKindImage && !forceDownload {
		hdr.Set("Content-Type", "image/jpeg")
		hdr.Set("Content-Disposition", `inline; filename*=UTF-8''`+encodedName)
	} else if (strings.HasPrefix(att.GetMimeType(), "video/") ||
		strings.HasPrefix(att.GetMimeType(), "audio/") ||
		att.GetKind() == pmedia.AttachmentKindVoice ||
		att.GetKind() == pmedia.AttachmentKindVideoNote) && !forceDownload {
		hdr.Set("Content-Type", att.GetMimeType())
		hdr.Set("Content-Disposition", `inline; filename*=UTF-8''`+encodedName)
	} else {
		ct := att.GetMimeType()
		if ct == "" {
			ct = "application/octet-stream"
		}
		hdr.Set("Content-Type", ct)
		hdr.Set("Content-Disposition", `attachment; filename*=UTF-8''`+encodedName)
	}
	c.Status(statusCode)
	_, _ = io.Copy(c.Writer, io.LimitReader(body, maxAttachmentServed))
}

type conversationAttachmentJSON struct {
	attachmentJSON
	MessageID string    `json:"message_id"`
	SenderID  string    `json:"sender_id"`
	CreatedAt time.Time `json:"created_at"`
}

// listConversationAttachments: GET /api/conversations/:id/attachments?kind=image|file&before=<att_id>&limit=40
func (h *Handler) listConversationAttachments(c *gin.Context) {
	kind := strings.TrimSpace(c.Query("kind"))
	if kind != "" && !pmedia.ValidAttachmentKind(kind) {
		httpx.Abort(c, http.StatusBadRequest, "Неизвестный тип вложения", reasonAttachmentInvalid)
		return
	}

	res, err := h.conversations.ListConversationAttachments(c.Request.Context(), &conversationv1.ListConversationAttachmentsRequest{
		ConversationId: c.Param("id"),
		Kind:           kind,
		BeforeId:       optString(strings.TrimSpace(c.Query("before"))),
		Limit:          queryInt(c, "limit"),
	})
	if err != nil {
		h.fail(c, err)
		return
	}

	items := make([]conversationAttachmentJSON, 0, len(res.GetItems()))
	for _, item := range res.GetItems() {
		if item.GetAttachment() == nil {
			continue
		}
		items = append(items, conversationAttachmentJSON{
			attachmentJSON: h.toAttachment(item.GetAttachment()),
			MessageID:      item.GetMessageId(),
			SenderID:       item.GetSenderId(),
			CreatedAt:      item.GetCreatedAt().AsTime(),
		})
	}
	var nextBefore *string
	if res.NextBefore != nil && *res.NextBefore != "" {
		s := *res.NextBefore
		nextBefore = &s
	}
	c.JSON(http.StatusOK, gin.H{
		"items":       items,
		"next_before": nextBefore,
	})
}
