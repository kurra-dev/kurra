package tenancy

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
)

// Limits on a tenant's name and slug, enforced by the admin API.
const (
	MaxTenantNameLen = 80
	MaxSlugLen       = 63
)

// ErrSlugTaken is returned by CreateTenant when another tenant already uses
// the slug. tenants.slug is unique across live and removed rows: a removed
// tenant keeps its slug until it is purged.
var ErrSlugTaken = errors.New("tenancy: slug already in use")

// ErrPurging is returned by RestoreTenant for a tenant whose purge has
// started. It can no longer be restored; repeating the purge finishes it.
var ErrPurging = errors.New("tenancy: tenant is being purged")

var slugPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)

// ValidSlug reports whether s is a well-formed tenant slug: lowercase
// letters, digits and inner hyphens, at most MaxSlugLen characters.
func ValidSlug(s string) bool {
	return len(s) <= MaxSlugLen && slugPattern.MatchString(s)
}

// DeriveSlug builds a slug from a human name. It always appends a short
// random token, not only on a collision: a fixed random suffix keeps a
// clash astronomically unlikely without a retry loop. The result satisfies
// ValidSlug.
func DeriveSlug(name string) string {
	var b strings.Builder
	dash := true // suppresses a leading hyphen and collapses runs
	for _, r := range strings.ToLower(name) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		case !dash:
			b.WriteByte('-')
			dash = true
		}
	}
	slug := strings.Trim(b.String(), "-")
	if slug == "" {
		slug = "org"
	}
	if len(slug) > 40 {
		slug = strings.TrimRight(slug[:40], "-")
	}
	return slug + "-" + randomSlugSuffix()
}

func randomSlugSuffix() string {
	buf := make([]byte, 4)
	if _, err := rand.Read(buf); err != nil {
		panic(err) // crypto/rand failing is unrecoverable
	}
	return hex.EncodeToString(buf)
}
