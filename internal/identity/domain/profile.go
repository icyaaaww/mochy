package domain

import (
	"fmt"
	"path"
	"strings"
	"unicode/utf8"
)

// MaxDisplayNameRunes bounds a stored display name.
const MaxDisplayNameRunes = 64

// DisplayName is a normalized display name: trimmed, non-empty and at most
// MaxDisplayNameRunes runes.
type DisplayName string

// ParseDisplayName validates user input; it never truncates.
func ParseDisplayName(raw string) (DisplayName, error) {
	s := strings.TrimSpace(raw)
	if s == "" || utf8.RuneCountInString(s) > MaxDisplayNameRunes {
		return "", fmt.Errorf("%w: %d runes", ErrInvalidDisplayName, utf8.RuneCountInString(s))
	}
	return DisplayName(s), nil
}

// NormalizeDisplayName turns an external claim into a DisplayName: empty
// falls back to ref.Subject, too long is truncated. It never fails.
func NormalizeDisplayName(raw string, ref SubjectRef) DisplayName {
	if s := truncateName(raw); s != "" {
		return DisplayName(s)
	}
	return DisplayName(truncateName(ref.Subject))
}

// truncateName trims raw and cuts it to MaxDisplayNameRunes; "" means absent.
func truncateName(raw string) string {
	s := strings.TrimSpace(raw)
	if utf8.RuneCountInString(s) <= MaxDisplayNameRunes {
		return s
	}
	return strings.TrimSpace(string([]rune(s)[:MaxDisplayNameRunes]))
}

// AvatarPrefix is the only place the avatar key prefix is defined.
const AvatarPrefix = ".profile/"

// FileKey is an object key in the files context, relative to an Owner scope.
type FileKey string

// AvatarKind tells whether AvatarRef names a file.
type AvatarKind string

const (
	AvatarNone AvatarKind = ""
	AvatarFile AvatarKind = "file"
)

// AvatarRef is None or a FileKey in the owner's scope.
type AvatarRef struct {
	Kind AvatarKind
	Key  FileKey
}

// checkAvatarKey keeps a key inside the owner's profile prefix: owner-relative,
// clean and without parent segments.
func checkAvatarKey(k FileKey) error {
	s := string(k)
	if !strings.HasPrefix(s, AvatarPrefix) || len(s) == len(AvatarPrefix) || path.Clean(s) != s || strings.Contains(s, "..") {
		return fmt.Errorf("%w: %q", ErrAvatarNotOwned, s)
	}
	return nil
}

// AvatarPolicy limits uploaded avatars.
type AvatarPolicy struct {
	ContentTypes []string
	MaxBytes     int64
}

// DefaultAvatarPolicy is what the old frontend could upload: png, jpeg,
// gif and webp up to 5 MiB.
var DefaultAvatarPolicy = AvatarPolicy{
	ContentTypes: []string{"image/png", "image/jpeg", "image/gif", "image/webp"},
	MaxBytes:     5 << 20,
}

// CheckAvatar returns ErrAvatarRejected for a disallowed type or size.
func CheckAvatar(contentType string, size int64, p AvatarPolicy) error {
	if size <= 0 || size > p.MaxBytes {
		return fmt.Errorf("%w: size %d", ErrAvatarRejected, size)
	}
	for _, ct := range p.ContentTypes {
		if ct == contentType {
			return nil
		}
	}
	return fmt.Errorf("%w: type %q", ErrAvatarRejected, contentType)
}
