// Package media - пути загруженных файлов (аватарки пользователей и групп): единственный источник истины
// о формате. Путь выдаёт Gateway после загрузки, user-service и conversation-service принимают только его
//
// путь - /media/avatars/<32 hex>.jpg: случайное имя (128 бит), поэтому его нельзя угадать,
// а файл по нему - всегда JPEG, который перекодировал сервер. Рядом лежит крупная версия для просмотра
// на весь экран: тот же путь с суффиксом _l (/media/avatars/<32 hex>_l.jpg); в базе хранится только маленькая
package media

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"path"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// URLPrefix - начало публичного пути; по нему nginx отдаёт файлы через Gateway
	URLPrefix = "/media/"
	// AvatarsDir - каталог аватарок: и префикс ключа в хранилище, и часть пути
	AvatarsDir = "avatars/"
	// AttachmentsDir - каталог вложений сообщений в объектном хранилище
	AttachmentsDir = "attachments/"
	// AvatarExt - аватарка всегда перекодируется в JPEG
	AvatarExt = ".jpg"
	// MaxAvatarHistory - сколько последних фото хранится в истории аватарок профиля или группы (с текущим);
	// старые сверх этого удаляются вместе с файлами
	MaxAvatarHistory = 5
	// MaxAttachmentsPerMessage - предел вложений в одном сообщении (альбом до 10 фото или до 10 файлов)
	MaxAttachmentsPerMessage = 10
	// MaxAttachmentFileNameRunes - предел длины отображаемого имени файла
	MaxAttachmentFileNameRunes = 180

	AttachmentKindImage     = "image"
	AttachmentKindFile      = "file"
	AttachmentKindVoice     = "voice"
	AttachmentKindVideoNote = "video_note"

	// MaxVoiceWaveformSamples - максимум столбиков осциллограммы голосового сообщения
	MaxVoiceWaveformSamples = 128
	// MaxVoiceDurationMs - максимальная длительность голосового сообщения (15 минут)
	MaxVoiceDurationMs = 15 * 60 * 1000
	// MaxVideoNoteDurationMs - максимальная длительность видеокружка (1 минута)
	MaxVideoNoteDurationMs = 60 * 1000
)

var (
	ErrInvalidAvatarURL     = errors.New("invalid avatar url")
	ErrInvalidAttachmentKey = errors.New("invalid attachment key")

	avatarName = regexp.MustCompile(`^[0-9a-f]{32}\.jpg$`)
	// avatarFile - маленький или крупный файл аватарки: то, что отдаёт GET /media/avatars/<имя>
	avatarFile = regexp.MustCompile(`^[0-9a-f]{32}(_l)?\.jpg$`)
	// attachmentKey - ключ объекта вложения в хранилище: attachments/<32 hex>(.jpg|_thumb.jpg|.bin)
	attachmentKey = regexp.MustCompile(`^attachments/[0-9a-f]{32}(_thumb\.jpg|\.jpg|\.bin)$`)
)

// LargeSuffix - суффикс имени крупной версии аватарки
const LargeSuffix = "_l"

// LargeName - имя файла крупной версии по имени обычной: <32 hex>_l.jpg
func LargeName(name string) string {
	return strings.TrimSuffix(name, AvatarExt) + LargeSuffix + AvatarExt
}

// ValidAvatarFile - имя файла, который можно отдать: маленькая или крупная версия аватарки
func ValidAvatarFile(name string) bool {
	return avatarFile.MatchString(name)
}

// NewAvatarName - случайное имя файла аватарки: <32 hex>.jpg
func NewAvatarName() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b) + AvatarExt, nil
}

// ValidAvatarName - имя файла аватарки из пути или запроса: только формат, который выдаёт NewAvatarName
func ValidAvatarName(name string) bool {
	return avatarName.MatchString(name)
}

// AvatarKey - ключ объекта в хранилище по имени файла
func AvatarKey(name string) string { return AvatarsDir + name }

// AvatarURL - публичный путь аватарки по имени файла
func AvatarURL(name string) string { return URLPrefix + AvatarsDir + name }

// AvatarNameFromURL - имя файла из пути, который выдал сервер; false - путь не наш
// (например, внешний URL, записанный до появления загрузки)
func AvatarNameFromURL(url string) (string, bool) {
	name, ok := strings.CutPrefix(url, URLPrefix+AvatarsDir)
	if !ok || !ValidAvatarName(name) {
		return "", false
	}
	return name, true
}

// NormalizeAvatarURL проверяет новое значение avatar_url перед записью: пустая строка - аватарку убрали
// (nil, запишется NULL), иначе принимается только путь, который выдал сервер
func NormalizeAvatarURL(url string) (*string, error) {
	if url == "" {
		return nil, nil
	}
	if _, ok := AvatarNameFromURL(url); !ok {
		return nil, ErrInvalidAvatarURL
	}
	return &url, nil
}

// NewAttachmentImageKeys возвращает пару ключей в хранилище для фото и его превью
func NewAttachmentImageKeys() (objectKey, thumbKey string, err error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", "", err
	}
	id := hex.EncodeToString(b)
	return AttachmentsDir + id + ".jpg", AttachmentsDir + id + "_thumb.jpg", nil
}

// NewAttachmentFileKey возвращает случайный ключ в хранилище для файла-документа
func NewAttachmentFileKey() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return AttachmentsDir + hex.EncodeToString(b) + ".bin", nil
}

// ValidAttachmentKey проверяет формат ключа вложения, выданного Gateway
func ValidAttachmentKey(key string) bool {
	return attachmentKey.MatchString(key)
}

// ValidAttachmentKind проверяет допустимый тип вложения (image, file, voice, video_note)
func ValidAttachmentKind(kind string) bool {
	return kind == AttachmentKindImage ||
		kind == AttachmentKindFile ||
		kind == AttachmentKindVoice ||
		kind == AttachmentKindVideoNote
}

// SanitizeFileName очищает имя файла от путей, управляющих символов и обрезает до допустимой длины
func SanitizeFileName(raw string) string {
	// убираем возможные пути Windows и POSIX
	s := strings.ReplaceAll(raw, `\`, "/")
	s = path.Base(strings.TrimSpace(s))
	if s == "." || s == "/" || s == ".." {
		s = ""
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if unicode.IsControl(r) || r == '/' || r == '\\' || r == '"' {
			continue
		}
		b.WriteRune(r)
	}
	cleaned := strings.TrimSpace(b.String())
	if cleaned == "" {
		return "file"
	}
	if utf8.RuneCountInString(cleaned) > MaxAttachmentFileNameRunes {
		ext := path.Ext(cleaned)
		extRunes := utf8.RuneCountInString(ext)
		if extRunes > 20 || extRunes >= MaxAttachmentFileNameRunes {
			ext = ""
			extRunes = 0
		}
		base := strings.TrimSuffix(cleaned, ext)
		runes := []rune(base)
		keep := MaxAttachmentFileNameRunes - extRunes
		if keep < 1 {
			keep = 1
		}
		if len(runes) > keep {
			runes = runes[:keep]
		}
		cleaned = strings.TrimSpace(string(runes)) + ext
	}
	return cleaned
}
