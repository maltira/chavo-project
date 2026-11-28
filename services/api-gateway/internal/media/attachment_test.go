package media

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"net/url"
	"testing"
	"time"
)

func makePNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: 80, G: 120, B: 200, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestProcessAttachmentImage(t *testing.T) {
	raw := makePNG(t, 1200, 600)
	res, err := ProcessAttachmentImage(raw)
	if err != nil {
		t.Fatalf("process: %v", err)
	}
	if res.Width != 1200 || res.Height != 600 || len(res.Full) == 0 || len(res.Thumb) == 0 {
		t.Fatalf("unexpected result: w=%d h=%d full=%d thumb=%d", res.Width, res.Height, len(res.Full), len(res.Thumb))
	}
	// миниатюра сохраняет пропорции 2:1 и вписывается в ThumbAttachmentSide
	thumbCfg, _, err := image.DecodeConfig(bytes.NewReader(res.Thumb))
	if err != nil || thumbCfg.Width != ThumbAttachmentSide || thumbCfg.Height != ThumbAttachmentSide/2 {
		t.Fatalf("thumb dims: %+v %v", thumbCfg, err)
	}

	// SVG и HTML отклоняются
	if _, err := ProcessAttachmentImage([]byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`)); err != ErrUnsupportedType {
		t.Fatalf("svg must fail with ErrUnsupportedType, got %v", err)
	}
}

func TestValidateAttachmentFile(t *testing.T) {
	mime, err := ValidateAttachmentFile([]byte("%PDF-1.7\nbody"), "report.pdf")
	if err != nil || mime != "application/pdf" {
		t.Fatalf("pdf: %q %v", mime, err)
	}
	if _, err := ValidateAttachmentFile([]byte("MZ\x90\x00"), "payload.exe"); err != ErrForbiddenFileType {
		t.Fatalf("exe must be blocked: %v", err)
	}
	if _, err := ValidateAttachmentFile([]byte("<html><script>alert(1)</script></html>"), "note.txt"); err != ErrForbiddenFileType {
		t.Fatalf("html disguised as txt must be blocked: %v", err)
	}
	if _, err := ValidateAttachmentFile([]byte(`<svg onload="alert(1)"/>`), "icon.xml"); err != ErrForbiddenFileType {
		t.Fatalf("svg disguised as xml must be blocked: %v", err)
	}
}

func TestAttachmentSigner(t *testing.T) {
	s := NewSigner("super-secret")
	raw := s.AttachmentURL("att-123", "thumb", false)
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if !s.Verify("att-123", "thumb", q.Get("exp"), q.Get("sig")) {
		t.Fatal("valid signature rejected")
	}
	if s.Verify("att-123", "", q.Get("exp"), q.Get("sig")) {
		t.Fatal("variant mismatch accepted")
	}
	if s.Verify("att-other", "thumb", q.Get("exp"), q.Get("sig")) {
		t.Fatal("id mismatch accepted")
	}

	// истёкшая подпись отклоняется
	s.now = func() time.Time { return time.Now().Add(attachmentSignTTL + time.Minute) }
	if s.Verify("att-123", "thumb", q.Get("exp"), q.Get("sig")) {
		t.Fatal("expired signature accepted")
	}
}
