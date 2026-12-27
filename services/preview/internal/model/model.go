// Package model defines domain types, sentinel errors, and validation helpers
// for the preview service.
package model

import (
	"errors"
	"regexp"
	"time"

	"github.com/samber/oops"
)

const (
	errDomain = "preview.model"

	// ReservedSlugStorybook is reserved for the built-in component library route (/preview/storybook/).
	ReservedSlugStorybook = "storybook"
)

var (
	// ErrInvalidSlug indicates a preview slug failed format validation.
	ErrInvalidSlug = errors.New("invalid preview slug")
	// ErrNotFound indicates the requested preview does not exist.
	ErrNotFound = errors.New("preview not found")
	// ErrExpired indicates the requested preview has passed its expiration time.
	ErrExpired = errors.New("preview expired")
	// ErrBundleTooLarge indicates a preview archive exceeded configured size or entry limits.
	ErrBundleTooLarge = errors.New("preview bundle too large")
	// ErrInvalidArchive indicates a preview archive is malformed or contains disallowed entries.
	ErrInvalidArchive = errors.New("invalid preview archive")
	// ErrPickTooLarge indicates a serialized pick event exceeded the maximum event line size.
	ErrPickTooLarge = errors.New("pick event too large")

	slugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)
)

// PreviewMeta describes a published preview bundle and its active version.
type PreviewMeta struct {
	Slug          string    `json:"slug"`
	Title         string    `json:"title"`
	ActiveVersion string    `json:"active_version"`
	CreatedAt     time.Time `json:"created_at"`
	ExpiresAt     time.Time `json:"expires_at"`
	FilesCount    int       `json:"files_count"`
	BytesTotal    int64     `json:"bytes_total"`
}

// PickEvent records a user selection submitted from inside a preview mockup.
type PickEvent struct {
	OptionID string    `json:"option_id"`
	Label    string    `json:"label"`
	Note     string    `json:"note,omitempty"`
	PickedAt time.Time `json:"picked_at"`
}

// ValidateSlug verifies that slug matches ^[a-z0-9][a-z0-9-]{0,63}$ and is not reserved.
func ValidateSlug(slug string) error {
	if !slugPattern.MatchString(slug) {
		return oops.In(errDomain).With("slug", slug).Wrapf(ErrInvalidSlug, "slug %q must match ^[a-z0-9][a-z0-9-]{0,63}$", slug)
	}
	if slug == ReservedSlugStorybook {
		return oops.In(errDomain).With("slug", slug).Wrapf(ErrInvalidSlug, "slug %q is reserved", slug)
	}
	return nil
}
