package media

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"golang.org/x/image/draw"
)

const (
	// MaxAttachmentImageBytes - предел загружаемого фото в сообщении (10 МиБ)
	MaxAttachmentImageBytes = 10 << 20
	// MaxAttachmentFileBytes - предел загружаемого файла-документа (25 МиБ)
	MaxAttachmentFileBytes = 25 << 20
	// MaxAttachmentVoiceBytes - предел голосового сообщения (10 МиБ)
	MaxAttachmentVoiceBytes = 10 << 20
	// MaxAttachmentVideoNoteBytes - предел видеокружка (15 МиБ)
	MaxAttachmentVideoNoteBytes = 15 << 20
	// MaxAttachmentSide - максимальная сторона фото после сжатия (пропорции сохраняются)
	MaxAttachmentSide = 2048
	// ThumbAttachmentSide - максимальная сторона миниатюры фото
	ThumbAttachmentSide = 480

	maxAttachmentPixels = 40_000_000
	maxAttachmentDim    = 10_000
	thumbJPEGQuality    = 80
	blurAttachmentSide  = 24
	blurJPEGQuality     = 35

	attachmentURLPrefix = "/api/media/attachments/"
	attachmentSignTTL   = 6 * time.Hour
)

var (
	// ErrFileTooLarge - файл превышает допустимый предел размера
	ErrFileTooLarge = errors.New("attachment file too large")
	// ErrForbiddenFileType - потенциально опасный исполняемый или активный файл
	ErrForbiddenFileType = errors.New("forbidden attachment file type")
)

var blockedExtensions = map[string]bool{
	".exe": true, ".bat": true, ".cmd": true, ".com": true, ".msi": true,
	".scr": true, ".pif": true, ".vbs": true, ".vbe": true, ".js": true,
	".jse": true, ".wsf": true, ".wsh": true, ".ps1": true, ".sh": true,
	".dll": true, ".cpl": true, ".hta": true, ".jar": true, ".app": true,
	".dmg": true, ".deb": true, ".rpm": true, ".apk": true, ".html": true,
	".htm": true, ".xhtml": true, ".svg": true,
}

var blockedMIMEs = map[string]bool{
	"text/html":                  true,
	"application/xhtml+xml":      true,
	"image/svg+xml":              true,
	"application/x-msdownload":   true,
	"application/x-executable":   true,
	"application/x-dosexec":      true,
	"application/javascript":     true,
	"text/javascript":            true,
	"application/x-sh":           true,
	"application/x-shellscript":  true,
}

var extMIMEs = map[string]string{
	".pdf":  "application/pdf",
	".zip":  "application/zip",
	".gz":   "application/gzip",
	".tar":  "application/x-tar",
	".7z":   "application/x-7z-compressed",
	".rar":  "application/vnd.rar",
	".txt":  "text/plain",
	".md":   "text/markdown",
	".csv":  "text/csv",
	".json": "application/json",
	".xml":  "application/xml",
	".doc":  "application/msword",
	".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	".xls":  "application/vnd.ms-excel",
	".xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	".ppt":  "application/vnd.ms-powerpoint",
	".pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
	".mp3":  "audio/mpeg",
	".ogg":  "audio/ogg",
	".wav":  "audio/wav",
	".mp4":  "video/mp4",
	".webm": "video/webm",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".png":  "image/png",
	".gif":  "image/gif",
	".webp": "image/webp",
}

// ProcessedImage - перекодированное фото (полная версия, миниатюра и микро-превью для блюра в JPEG без EXIF) и размеры
type ProcessedImage struct {
	Full     []byte
	Thumb    []byte
	BlurData string
	Width    int
	Height   int
}

// IsSupportedImage определяет по magic bytes, является ли буфер растровым изображением JPEG/PNG/GIF/WebP
func IsSupportedImage(data []byte) bool {
	if len(data) == 0 {
		return false
	}
	_, ok := allowedFormats[http.DetectContentType(data)]
	return ok
}

// ProcessAttachmentImage проверяет изображение, перекодирует его с сохранением пропорций (удаляя EXIF и хвосты)
// и собирает миниатюру
func ProcessAttachmentImage(data []byte) (*ProcessedImage, error) {
	if len(data) == 0 {
		return nil, ErrInvalidImage
	}
	if len(data) > MaxAttachmentImageBytes {
		return nil, ErrFileTooLarge
	}
	wantFormat, ok := allowedFormats[http.DetectContentType(data)]
	if !ok {
		return nil, ErrUnsupportedType
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || format != wantFormat {
		return nil, ErrInvalidImage
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxAttachmentDim || cfg.Height > maxAttachmentDim || cfg.Width*cfg.Height > maxAttachmentPixels {
		return nil, ErrInvalidImage
	}

	img, format, err := image.Decode(bytes.NewReader(data))
	if err != nil || format != wantFormat {
		return nil, ErrInvalidImage
	}
	b := img.Bounds()
	fullW, fullH := fitDimensions(b.Dx(), b.Dy(), MaxAttachmentSide)
	full, err := encodeFit(img, fullW, fullH, jpegQuality)
	if err != nil {
		return nil, err
	}
	thumbW, thumbH := fitDimensions(fullW, fullH, ThumbAttachmentSide)
	thumb, err := encodeFit(img, thumbW, thumbH, thumbJPEGQuality)
	if err != nil {
		return nil, err
	}
	blurW, blurH := fitDimensions(fullW, fullH, blurAttachmentSide)
	blurBytes, err := encodeFit(img, blurW, blurH, blurJPEGQuality)
	if err != nil {
		return nil, err
	}
	blurData := "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(blurBytes)
	return &ProcessedImage{Full: full, Thumb: thumb, BlurData: blurData, Width: fullW, Height: fullH}, nil
}

func fitDimensions(w, h, maxSide int) (int, int) {
	if w <= maxSide && h <= maxSide {
		return w, h
	}
	if w >= h {
		nh := max(1, h*maxSide/w)
		return maxSide, nh
	}
	nw := max(1, w*maxSide/h)
	return nw, maxSide
}

func encodeFit(img image.Image, w, h, quality int) ([]byte, error) {
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(dst, dst.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.CatmullRom.Scale(dst, dst.Bounds(), img, img.Bounds(), draw.Over, nil)

	var out bytes.Buffer
	if err := jpeg.Encode(&out, dst, &jpeg.Options{Quality: quality}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// ValidateAttachmentFile проверяет документ по размеру, расширению и magic bytes и возвращает безопасный MIME
func ValidateAttachmentFile(data []byte, fileName string) (string, error) {
	if len(data) == 0 {
		return "", ErrInvalidImage
	}
	if len(data) > MaxAttachmentFileBytes {
		return "", ErrFileTooLarge
	}
	ext := strings.ToLower(path.Ext(strings.TrimSpace(fileName)))
	if blockedExtensions[ext] {
		return "", ErrForbiddenFileType
	}
	detected := strings.ToLower(http.DetectContentType(data))
	if semi := strings.IndexByte(detected, ';'); semi >= 0 {
		detected = strings.TrimSpace(detected[:semi])
	}
	if blockedMIMEs[detected] {
		return "", ErrForbiddenFileType
	}
	// текстовый файл, начинающийся с <svg, тоже режем
	if detected == "text/xml" || detected == "text/plain" {
		sample := strings.ToLower(strings.TrimSpace(string(data[:min(len(data), 512)])))
		if strings.Contains(sample, "<svg") || strings.Contains(sample, "<html") || strings.Contains(sample, "<!doctype html") {
			return "", ErrForbiddenFileType
		}
	}
	if mapped, ok := extMIMEs[ext]; ok {
		return mapped, nil
	}
	if detected == "" {
		return "application/octet-stream", nil
	}
	return detected, nil
}

func hasEBMLMagic(data []byte) bool {
	return len(data) >= 4 && data[0] == 0x1A && data[1] == 0x45 && data[2] == 0xDF && data[3] == 0xA3
}

func hasOggMagic(data []byte) bool {
	return len(data) >= 4 && string(data[:4]) == "OggS"
}

func hasMP4Magic(data []byte) bool {
	return len(data) >= 8 && string(data[4:8]) == "ftyp"
}

func hasWAVMagic(data []byte) bool {
	return len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WAVE"
}

func hasMP3Magic(data []byte) bool {
	if len(data) >= 3 && string(data[:3]) == "ID3" {
		return true
	}
	return len(data) >= 2 && data[0] == 0xFF && (data[1]&0xE0) == 0xE0
}

// ValidateAttachmentVoice проверяет голосовое сообщение по размеру и magic bytes (WebM/Ogg/MP4/WAV/MP3)
func ValidateAttachmentVoice(data []byte, fileName string) (string, error) {
	if len(data) == 0 {
		return "", ErrInvalidImage
	}
	if len(data) > MaxAttachmentVoiceBytes {
		return "", ErrFileTooLarge
	}
	ext := strings.ToLower(path.Ext(strings.TrimSpace(fileName)))
	if blockedExtensions[ext] {
		return "", ErrForbiddenFileType
	}
	switch {
	case hasOggMagic(data):
		return "audio/ogg", nil
	case hasEBMLMagic(data):
		return "audio/webm", nil
	case hasMP4Magic(data):
		return "audio/mp4", nil
	case hasWAVMagic(data):
		return "audio/wav", nil
	case hasMP3Magic(data):
		return "audio/mpeg", nil
	default:
		return "", ErrUnsupportedType
	}
}

// ValidateAttachmentVideoNote проверяет видеокружок по размеру и magic bytes (WebM/MP4)
func ValidateAttachmentVideoNote(data []byte, fileName string) (string, error) {
	if len(data) == 0 {
		return "", ErrInvalidImage
	}
	if len(data) > MaxAttachmentVideoNoteBytes {
		return "", ErrFileTooLarge
	}
	ext := strings.ToLower(path.Ext(strings.TrimSpace(fileName)))
	if blockedExtensions[ext] {
		return "", ErrForbiddenFileType
	}
	switch {
	case hasEBMLMagic(data):
		return "video/webm", nil
	case hasMP4Magic(data):
		return "video/mp4", nil
	default:
		return "", ErrUnsupportedType
	}
}

// Signer подписывает и проверяет короткоживущие URL вложений для <img> и скачивания в браузере
type Signer struct {
	key []byte
	now func() time.Time
}

func NewSigner(secret string) *Signer {
	if secret == "" {
		return &Signer{now: time.Now}
	}
	sum := sha256.Sum256([]byte("chavo-attachment-url-v1:" + secret))
	return &Signer{key: sum[:], now: time.Now}
}

func (s *Signer) sign(id, variant string, exp int64) string {
	mac := hmac.New(sha256.New, s.key)
	_, _ = mac.Write([]byte(id + "|" + variant + "|" + strconv.FormatInt(exp, 10)))
	return hex.EncodeToString(mac.Sum(nil))
}

// AttachmentURL возвращает подписанный относительный путь /api/media/attachments/<id>?...
func (s *Signer) AttachmentURL(id, variant string, download bool) string {
	if s == nil || len(s.key) == 0 || id == "" {
		return ""
	}
	exp := s.now().Add(attachmentSignTTL).Unix()
	q := url.Values{}
	if variant != "" {
		q.Set("variant", variant)
	}
	if download {
		q.Set("download", "1")
	}
	q.Set("exp", strconv.FormatInt(exp, 10))
	q.Set("sig", s.sign(id, variant, exp))
	return attachmentURLPrefix + url.PathEscape(id) + "?" + q.Encode()
}

// Verify проверяет HMAC-подпись и срок действия ссылки на вложение
func (s *Signer) Verify(id, variant, expRaw, sig string) bool {
	if s == nil || len(s.key) == 0 || id == "" || expRaw == "" || sig == "" {
		return false
	}
	exp, err := strconv.ParseInt(expRaw, 10, 64)
	if err != nil || exp < s.now().Unix() {
		return false
	}
	got, err := hex.DecodeString(sig)
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, s.key)
	_, _ = mac.Write([]byte(id + "|" + variant + "|" + strconv.FormatInt(exp, 10)))
	return hmac.Equal(got, mac.Sum(nil))
}
