package api_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func uploadAttachmentReq(t *testing.T, e *env, tok, fieldKind, fileName string, data []byte) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if fieldKind != "" {
		if err := mw.WriteField("kind", fieldKind); err != nil {
			t.Fatal(err)
		}
	}
	fw, err := mw.CreateFormFile("file", fileName)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/api/media/attachments", &buf)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	if tok != "" {
		r.Header.Set("Authorization", "Bearer "+tok)
	}
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, r)
	return w
}

func testPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{R: 255, G: 0, B: 0, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestAttachmentUploadServeAndDelete(t *testing.T) {
	e := newEnv(t)
	_, aliceTok := e.login(t, true)
	_, bobTok := e.login(t, true)

	// фото: автоопределение kind=image, перекодирование, миниатюра, подписанный URL
	w := uploadAttachmentReq(t, e, aliceTok, "", "vacation.png", testPNG(t, 800, 400))
	if w.Code != http.StatusCreated {
		t.Fatalf("upload image: %d %s", w.Code, w.Body.String())
	}
	att := decode(t, w)
	if att["kind"] != "image" || att["width"] != float64(800) || att["height"] != float64(400) || att["thumb_url"] == nil {
		t.Fatalf("image metadata: %v", att)
	}
	if _, leaked := att["object_key"]; leaked {
		t.Fatalf("object_key leaked to client: %v", att)
	}

	// отдача миниатюры по подписанному URL работает без Authorization
	thumbURL, _ := att["thumb_url"].(string)
	gw := e.do(http.MethodGet, thumbURL, "", "")
	if gw.Code != http.StatusOK || gw.Header().Get("Content-Type") != "image/jpeg" ||
		gw.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("serve thumb: %d %v", gw.Code, gw.Header())
	}

	// подделанная подпись отклоняется
	badSig := e.do(http.MethodGet, "/api/media/attachments/"+att["id"].(string)+"?exp=9999999999&sig=deadbeef", "", "")
	if badSig.Code != http.StatusForbidden {
		t.Fatalf("bad sig: %d", badSig.Code)
	}

	// без подписи: владелец по Bearer получает файл, чужой - 404, аноним - 401
	rawPath := "/api/media/attachments/" + att["id"].(string)
	if anon := e.do(http.MethodGet, rawPath, "", ""); anon.Code != http.StatusUnauthorized {
		t.Fatalf("anon: %d", anon.Code)
	}
	if foreign := e.do(http.MethodGet, rawPath, bobTok, ""); foreign.Code != http.StatusNotFound {
		t.Fatalf("foreign bearer: %d", foreign.Code)
	}
	if own := e.do(http.MethodGet, rawPath, aliceTok, ""); own.Code != http.StatusOK {
		t.Fatalf("owner bearer: %d", own.Code)
	}

	// документ (PDF) отдаётся с Content-Disposition: attachment
	fw := uploadAttachmentReq(t, e, aliceTok, "file", "spec.pdf", []byte("%PDF-1.7\ncontent"))
	if fw.Code != http.StatusCreated {
		t.Fatalf("upload pdf: %d %s", fw.Code, fw.Body.String())
	}
	pdf := decode(t, fw)
	if pdf["kind"] != "file" || pdf["mime_type"] != "application/pdf" {
		t.Fatalf("pdf metadata: %v", pdf)
	}
	dl := e.do(http.MethodGet, pdf["url"].(string), "", "")
	if dl.Code != http.StatusOK || !strings.HasPrefix(dl.Header().Get("Content-Disposition"), "attachment;") {
		t.Fatalf("serve pdf: %d %v", dl.Code, dl.Header())
	}

	// опасный .exe отклоняется с 415
	exe := uploadAttachmentReq(t, e, aliceTok, "file", "virus.exe", []byte("MZ\x90\x00"))
	expect(t, exe, http.StatusUnsupportedMediaType, "ATTACHMENT_TYPE_FORBIDDEN")

	// удаление pending-вложения чистит хранилище
	del := e.do(http.MethodDelete, "/api/media/attachments/"+att["id"].(string), aliceTok, "")
	if del.Code != http.StatusOK {
		t.Fatalf("delete pending: %d %s", del.Code, del.Body.String())
	}
	if len(e.media.objects) != 1 { // остался только PDF
		t.Fatalf("expected 1 object left in store, got %d", len(e.media.objects))
	}
}

func TestAttachmentUploadVoiceAndVideoNote(t *testing.T) {
	e := newEnv(t)
	_, aliceTok := e.login(t, true)

	// голосовое с duration_ms и waveform
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("kind", "voice")
	_ = mw.WriteField("duration_ms", "4200")
	_ = mw.WriteField("waveform", "[10,50,95,30]")
	fw, _ := mw.CreateFormFile("file", "voice.ogg")
	_, _ = fw.Write([]byte("OggS\x00\x02opus-voice-payload"))
	_ = mw.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/media/attachments", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+aliceTok)
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("upload voice: %d %s", w.Code, w.Body.String())
	}
	voice := decode(t, w)
	if voice["kind"] != "voice" || voice["mime_type"] != "audio/ogg" || voice["duration_ms"] != float64(4200) {
		t.Fatalf("voice metadata: %v", voice)
	}
	wf, _ := voice["waveform"].([]any)
	if len(wf) != 4 {
		t.Fatalf("expected 4 waveform bars, got %v", voice["waveform"])
	}
	// голосовое отдаётся inline
	serve := e.do(http.MethodGet, voice["url"].(string), "", "")
	if serve.Code != http.StatusOK || !strings.HasPrefix(serve.Header().Get("Content-Disposition"), "inline;") {
		t.Fatalf("serve voice: %d %v", serve.Code, serve.Header())
	}

	// видеокружок (WebM)
	vn := uploadAttachmentReq(t, e, aliceTok, "video_note", "circle.webm", []byte{0x1A, 0x45, 0xDF, 0xA3, 0x9F, 0x42})
	if vn.Code != http.StatusCreated {
		t.Fatalf("upload video_note: %d %s", vn.Code, vn.Body.String())
	}
	vnData := decode(t, vn)
	if vnData["kind"] != "video_note" || vnData["mime_type"] != "video/webm" {
		t.Fatalf("video_note metadata: %v", vnData)
	}
}
