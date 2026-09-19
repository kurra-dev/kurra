// Package pagination is the shared opaque keyset-cursor codec and
// page-size bounding every List* store implementation in this codebase
// uses. Previously duplicated by hand in internal/catalog/postgres and
// internal/advisory/postgres (encodeCursor/decodeCursor and friends) —
// this is that logic, generalized to N opaque fields instead of three
// near-duplicate single/pair/version variants, plus the ErrInvalidCursor
// sentinel neither of those had.
package pagination

import (
	"encoding/base64"
	"errors"
	"strings"

	"github.com/google/uuid"
)

// ErrInvalidCursor is returned by Decode/DecodeUUIDTiebreak when cursor
// isn't a validly-shaped, validly-typed cursor this package produced —
// a client-supplied decode failure, not a database error. Handlers
// should check errors.Is(err, ErrInvalidCursor) and respond 400
// bad_request, falling back to WriteInternalError (500) only for
// anything else a store's List method returns.
var ErrInvalidCursor = errors.New("pagination: invalid cursor")

// fieldSep separates a cursor's packed fields — a non-printable byte
// that can't collide with a real field value (names, UUIDs, RFC3339
// timestamps never contain it).
const fieldSep = "\x1f"

// DefaultLimit/MaxLimit are the page-size defaults every List store in
// this codebase uses via BoundLimit, unless a specific endpoint has a
// reason to differ (none have, yet).
const (
	DefaultLimit = 50
	MaxLimit     = 200
)

// Encode packs fields into an opaque base64 cursor. Callers must treat
// the result as opaque, but it's plain base64 underneath, not anything
// requiring a stored side table.
func Encode(fields ...string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strings.Join(fields, fieldSep)))
}

// Decode unpacks a cursor Encode produced, requiring exactly n fields.
// Returns ErrInvalidCursor — never a raw base64/format error — on any
// shape mismatch, so every caller can errors.Is against one sentinel
// rather than pattern-matching an error string.
func Decode(cursor string, n int) ([]string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return nil, ErrInvalidCursor
	}
	fields := strings.Split(string(raw), fieldSep)
	if len(fields) != n {
		return nil, ErrInvalidCursor
	}
	return fields, nil
}

// DecodeUUIDTiebreak decodes an n-field cursor whose last field is a
// uuid-typed tie-breaker, additionally validating that field actually
// parses as a UUID. Every store this package backs besides
// catalog/advisory (both int64-tie-broken) tie-breaks on a uuid primary
// key instead — Decode alone can't catch a cursor that's the right
// shape but carries a non-UUID string in the id slot, and letting that
// reach Postgres as a query parameter surfaces as a generic
// type-mismatch DB error (500) instead of ErrInvalidCursor (400). The
// returned id is a plain string, matching how every domain type in this
// codebase already represents an id (see e.g. upstream.Upstream.ID) —
// uuid.UUID is used here only to validate the format, not to change
// that representation.
func DecodeUUIDTiebreak(cursor string, n int) ([]string, string, error) {
	fields, err := Decode(cursor, n)
	if err != nil {
		return nil, "", err
	}
	id := fields[n-1]
	if _, err := uuid.Parse(id); err != nil {
		return nil, "", ErrInvalidCursor
	}
	return fields, id, nil
}

// BoundLimit clamps a caller-supplied page size to [1, max], defaulting
// to def when limit is unset (<=0).
func BoundLimit(limit, def, max int) int {
	if limit <= 0 {
		return def
	}
	if limit > max {
		return max
	}
	return limit
}
