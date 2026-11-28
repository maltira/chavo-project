package media

import (
	"errors"
	"strings"
	"testing"
)

func TestNewAvatarNameIsValidAndRandom(t *testing.T) {
	a, err := NewAvatarName()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := NewAvatarName()
	if !ValidAvatarName(a) || a == b {
		t.Fatalf("names: %q %q", a, b)
	}
	if got := AvatarURL(a); got != "/media/avatars/"+a {
		t.Fatalf("url: %q", got)
	}
	if got := AvatarKey(a); got != "avatars/"+a {
		t.Fatalf("key: %q", got)
	}
}

func TestAvatarNameFromURL(t *testing.T) {
	name := strings.Repeat("a", 32) + ".jpg"
	if got, ok := AvatarNameFromURL("/media/avatars/" + name); !ok || got != name {
		t.Fatalf("own url: %q %v", got, ok)
	}
	for _, bad := range []string{
		"https://example.com/e2e.png",
		"/media/avatars/../../etc/passwd",
		"/media/avatars/" + strings.Repeat("A", 32) + ".jpg", // только нижний регистр
		"/media/avatars/" + strings.Repeat("a", 32) + ".png",
		"/media/avatars/" + strings.Repeat("a", 31) + ".jpg",
		"/media/other/" + name,
		"/media/avatars/" + name + "?x=1",
		"",
	} {
		if _, ok := AvatarNameFromURL(bad); ok {
			t.Fatalf("must reject %q", bad)
		}
	}
}

func TestNormalizeAvatarURL(t *testing.T) {
	if got, err := NormalizeAvatarURL(""); err != nil || got != nil {
		t.Fatalf("empty clears: %v %v", got, err)
	}
	own := AvatarURL(strings.Repeat("0", 32) + ".jpg")
	if got, err := NormalizeAvatarURL(own); err != nil || *got != own {
		t.Fatalf("own: %v %v", got, err)
	}
	if _, err := NormalizeAvatarURL("https://tracker.example/pixel.gif"); !errors.Is(err, ErrInvalidAvatarURL) {
		t.Fatalf("external: %v", err)
	}
}

func TestLargeAvatarNames(t *testing.T) {
	name, err := NewAvatarName()
	if err != nil {
		t.Fatal(err)
	}
	large := LargeName(name)
	if large != strings.TrimSuffix(name, ".jpg")+"_l.jpg" {
		t.Fatalf("large name = %q", large)
	}
	// отдаются обе версии, а в базу попадает только маленькая
	if !ValidAvatarFile(name) || !ValidAvatarFile(large) || !ValidAvatarName(name) || ValidAvatarName(large) {
		t.Fatalf("validation: %q %q", name, large)
	}
	if _, err := NormalizeAvatarURL(AvatarURL(large)); !errors.Is(err, ErrInvalidAvatarURL) {
		t.Fatalf("large url must not be stored: %v", err)
	}
	for _, bad := range []string{"", "../x.jpg", name + "x", strings.ToUpper(large), "abc_l.jpg", large + ".png", strings.Replace(large, "_l", "_x", 1)} {
		if ValidAvatarFile(bad) {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestAttachmentKeysAndSanitizeFileName(t *testing.T) {
	img, thumb, err := NewAttachmentImageKeys()
	if err != nil {
		t.Fatal(err)
	}
	fileKey, err := NewAttachmentFileKey()
	if err != nil {
		t.Fatal(err)
	}
	for _, good := range []string{img, thumb, fileKey} {
		if !ValidAttachmentKey(good) {
			t.Errorf("expected valid key: %q", good)
		}
	}
	for _, bad := range []string{
		"",
		"avatars/" + strings.Repeat("a", 32) + ".jpg",
		"attachments/../x.jpg",
		"attachments/" + strings.Repeat("A", 32) + ".jpg",
		"attachments/" + strings.Repeat("a", 32) + ".exe",
		"attachments/short.bin",
	} {
		if ValidAttachmentKey(bad) {
			t.Errorf("expected invalid key: %q", bad)
		}
	}
	if got := SanitizeFileName(`C:\Users\me\secret\"report.pdf"`); got != "report.pdf" {
		t.Fatalf("sanitize windows path: %q", got)
	}
	if got := SanitizeFileName("../../etc/passwd"); got != "passwd" {
		t.Fatalf("sanitize traversal: %q", got)
	}
	if got := SanitizeFileName("   \x00\n  "); got != "file" {
		t.Fatalf("sanitize empty: %q", got)
	}
	long := strings.Repeat("а", 250) + ".docx"
	if got := SanitizeFileName(long); !strings.HasSuffix(got, ".docx") || len([]rune(got)) > MaxAttachmentFileNameRunes {
		t.Fatalf("sanitize long: %q (%d runes)", got, len([]rune(got)))
	}
}
