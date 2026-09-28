package api

import (
	"encoding/base64"
	"encoding/json"
	"sort"
	"time"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/pagination"
)

// activityCursor is listMyActivityHandler's own opaque pagination
// cursor — one audit.Store.ListForTenant cursor per reachable tenant,
// tracked independently, since each tenant's own audit trail is a
// separately-ordered source being merged into one global newest-first
// feed. Deliberately NOT pagination.Encode/Decode's format (that's
// fixed-arity, built for a single ordered source's cursor); this is N
// of them. Still opaque to the caller either way (contributing/api.md
// §9's "treat the cursor as opaque" contract) — a bespoke shape here
// doesn't violate that, it just isn't the same bespoke shape as every
// single-source store's cursor.
type activityCursor struct {
	// Tenants maps tenant ID -> that tenant's own last ListForTenant
	// cursor. A tenant absent from both this map and Done hasn't been
	// queried yet — fetch from the top.
	Tenants map[string]string `json:"t,omitempty"`
	// Done marks a tenant as fully exhausted, so later pages skip
	// querying it again for zero rows every time.
	Done map[string]bool `json:"d,omitempty"`
}

// decodeActivityCursor decodes a cursor listMyActivityHandler
// previously handed back — "" (the first page) decodes to the zero
// activityCursor, which starts every reachable tenant fresh.
func decodeActivityCursor(s string) (activityCursor, error) {
	var c activityCursor
	if s == "" {
		return c, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return activityCursor{}, pagination.ErrInvalidCursor
	}
	if err := json.Unmarshal(raw, &c); err != nil {
		return activityCursor{}, pagination.ErrInvalidCursor
	}
	return c, nil
}

// encode is never fed anything but plain map[string]string/bool
// fields, so json.Marshal on it cannot fail.
func (c activityCursor) encode() string {
	raw, err := json.Marshal(c)
	if err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}

// activityTenantPage is one reachable tenant's freshly fetched
// candidate page, tagged with what mergeActivityPage needs to fold it
// into the merged result and correctly advance that tenant's own
// cursor afterward.
type activityTenantPage struct {
	tenantName string
	page       audit.Page
}

// taggedActivityEvent is one merged row, still carrying which
// tenant it came from — listMyActivityHandler turns this into a
// myActivityRow for the response.
type taggedActivityEvent struct {
	event      audit.Event
	tenantName string
}

// mergeActivityPage k-way merges every reachable, non-exhausted
// tenant's freshly fetched candidate page (each fetched at exactly
// `limit` rows — see listMyActivityHandler, which asks every tenant
// for `limit`, never a fixed cap) into one newest-first page of at
// most `limit` rows, and computes the activityCursor the next page
// should resume from.
//
// Correctness rests on one fact: fetching `limit` rows from EVERY
// source is always enough to build the next `limit`-row page of their
// merge, because at most `limit` of any single source's rows can rank
// in a merged set of size `limit`. Each tenant's own cursor then
// advances only as far as the last row of ITS OWN that this page
// actually included:
//   - none of it made the cut (crowded out by other tenants' newer
//     rows) — don't advance at all, so the next page re-fetches the
//     same candidates and gives them another chance once whatever's
//     currently newer elsewhere is drained;
//   - all of it made the cut and there's more beyond — advance to that
//     tenant's own NextCursor;
//   - all of it made the cut and there's nothing more — mark Done;
//   - only some of it made the cut — build a fresh cursor from the
//     last row actually shown (pagination.Encode, the exact format
//     audit/postgres.Store.ListForTenant already decodes), never
//     skipping past a row this page didn't show.
//
// See TestMergeActivityPage_DeepPagination for the proof: a full
// multi-page walk across several tenants with interleaved timestamps,
// asserting no row is ever skipped or duplicated.
func mergeActivityPage(fetched map[string]activityTenantPage, prev activityCursor, limit int) ([]taggedActivityEvent, activityCursor, bool) {
	type candidate struct {
		taggedActivityEvent
		tenantID string
	}
	var all []candidate
	for tenantID, tp := range fetched {
		for _, e := range tp.page.Rows {
			all = append(all, candidate{
				taggedActivityEvent: taggedActivityEvent{event: e, tenantName: tp.tenantName},
				tenantID:            tenantID,
			})
		}
	}
	// Newest first; ties broken by tenant_id purely for a deterministic
	// *output* order — never affects a tenant's own cursor, which only
	// depends on how many of ITS rows were consumed, not their relative
	// order against another tenant's.
	sort.SliceStable(all, func(i, j int) bool {
		if !all[i].event.CreatedAt.Equal(all[j].event.CreatedAt) {
			return all[i].event.CreatedAt.After(all[j].event.CreatedAt)
		}
		return all[i].tenantID < all[j].tenantID
	})
	if len(all) > limit {
		all = all[:limit]
	}

	rows := make([]taggedActivityEvent, len(all))
	consumed := make(map[string]int, len(fetched))
	for i, c := range all {
		rows[i] = c.taggedActivityEvent
		consumed[c.tenantID]++
	}

	next := activityCursor{Tenants: map[string]string{}, Done: map[string]bool{}}
	for id := range prev.Done {
		next.Done[id] = true // carried forward: never re-queried below.
	}
	hasMore := false
	for tenantID, tp := range fetched {
		used := consumed[tenantID]
		switch {
		case len(tp.page.Rows) == 0:
			next.Done[tenantID] = true
		case used == 0:
			next.Tenants[tenantID] = prev.Tenants[tenantID]
			hasMore = true
		case used == len(tp.page.Rows) && !tp.page.HasMore:
			next.Done[tenantID] = true
		case used == len(tp.page.Rows): // && tp.page.HasMore
			next.Tenants[tenantID] = tp.page.NextCursor
			hasMore = true
		default: // 0 < used < len(tp.page.Rows)
			last := tp.page.Rows[used-1]
			next.Tenants[tenantID] = pagination.Encode(last.CreatedAt.Format(time.RFC3339Nano), last.ID)
			hasMore = true
		}
	}
	return rows, next, hasMore
}
