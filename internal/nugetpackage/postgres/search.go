package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/nugetpackage"
)

// likeEscaper escapes the wildcards of a LIKE pattern.
var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// keptVersion is the condition on the version row v of the versions q keeps:
// ready, listed and allowed by its filters (nugetpackage.SearchQuery.Keeps).
func keptVersion(q nugetpackage.SearchQuery) (string, []any) {
	cond := "v.state = 'ready' AND v.listed"
	var args []any
	if !q.Prerelease {
		cond += " AND strpos(v.version_key, '-') = 0"
	}
	if !q.SemVer2 {
		cond += " AND NOT v.is_semver2"
	}
	if q.PackageType != "" {
		cond += ` AND CASE WHEN jsonb_typeof(v.metadata->'packageTypes') = 'array' AND jsonb_array_length(v.metadata->'packageTypes') > 0
			THEN EXISTS (SELECT 1 FROM jsonb_array_elements(v.metadata->'packageTypes') AS t WHERE lower(t->>'name') = lower(?))
			ELSE lower(?) = lower(?) END`
		args = append(args, q.PackageType, q.PackageType, nugetpackage.DefaultPackageType)
	}
	return cond, args
}

type searchPageRow struct {
	Total      int            `bun:"total"`
	ID         sql.NullString `bun:"id"`
	PackageKey sql.NullString `bun:"package_key"`
	DisplayID  sql.NullString `bun:"display_id"`
}

type searchVersionRow struct {
	PackageID  string `bun:"package_id"`
	ID         string `bun:"id"`
	VersionKey string `bun:"version_key"`
}

// Search reads one snapshot in three bounded statements: the page of
// matching packages with the total, the kept version keys of those packages,
// and the newest kept version of each in full.
func (s *Store) Search(ctx context.Context, tenantID, registryID string, q nugetpackage.SearchQuery) (nugetpackage.SearchPage, error) {
	kept, keptArgs := keptVersion(q)
	where := "p.tenant_id = ? AND p.registry_id = ? AND EXISTS (SELECT 1 FROM nuget_package_versions v WHERE v.package_id = p.id AND " + kept + ")"
	args := append([]any{tenantID, registryID}, keptArgs...)
	for _, word := range strings.Fields(strings.ToLower(q.Q)) {
		pattern := "%" + likeEscaper.Replace(word) + "%"
		where += ` AND (p.package_key LIKE ? OR EXISTS (SELECT 1 FROM nuget_package_versions w
			WHERE w.package_id = p.id AND w.state = 'ready' AND w.listed
			AND (lower(w.metadata->>'title') LIKE ? OR lower(w.metadata->>'tags') LIKE ?)))`
		args = append(args, pattern, pattern, pattern)
	}
	args = append(args, max(q.Take, 0), max(q.Skip, 0))

	var page nugetpackage.SearchPage
	err := s.db.RunInTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true}, func(ctx context.Context, tx bun.Tx) error {
		var rows []searchPageRow
		// The LATERAL join keeps one row, and so the total, when the page is
		// past the last match.
		if err := tx.NewRaw(`WITH matched AS (SELECT p.id, p.package_key, p.display_id FROM nuget_packages p WHERE `+where+`)
			SELECT (SELECT count(*) FROM matched) AS total, m.id, m.package_key, m.display_id
			FROM (SELECT 1) AS one
			LEFT JOIN LATERAL (SELECT * FROM matched ORDER BY package_key LIMIT ? OFFSET ?) AS m ON true`,
			args...).Scan(ctx, &rows); err != nil {
			return err
		}
		ids := make([]string, 0, len(rows))
		for _, r := range rows {
			page.Total = r.Total
			if r.ID.Valid {
				ids = append(ids, r.ID.String)
				page.Hits = append(page.Hits, nugetpackage.SearchHit{Key: r.PackageKey.String, DisplayID: r.DisplayID.String})
			}
		}
		if q.IDsOnly || len(ids) == 0 {
			return nil
		}
		return loadHitVersions(ctx, tx, ids, page.Hits, kept, keptArgs)
	})
	if err != nil {
		return nugetpackage.SearchPage{}, err
	}
	return page, nil
}

// loadHitVersions fills the versions of hits, whose package row ids are ids
// in the same order.
func loadHitVersions(ctx context.Context, tx bun.Tx, ids []string, hits []nugetpackage.SearchHit, kept string, keptArgs []any) error {
	var rows []searchVersionRow
	if err := tx.NewRaw(`SELECT v.package_id, v.id, v.version_key FROM nuget_package_versions v
		WHERE v.package_id IN (?) AND `+kept+` ORDER BY v.package_id, v.created_at, v.id`,
		append([]any{bun.List(ids)}, keptArgs...)...).Scan(ctx, &rows); err != nil {
		return err
	}
	byPackage := make(map[string][]searchVersionRow, len(ids))
	for _, r := range rows {
		byPackage[r.PackageID] = append(byPackage[r.PackageID], r)
	}
	// Under the snapshot every matched package has a kept version.
	latest := make([]string, len(ids))
	for i, id := range ids {
		group := byPackage[id]
		if len(group) == 0 {
			return fmt.Errorf("nuget search: package %s matched with no kept version", id)
		}
		slices.SortStableFunc(group, func(a, b searchVersionRow) int { return nugetpackage.CompareKeys(a.VersionKey, b.VersionKey) })
		keys := make([]string, len(group))
		for j, r := range group {
			keys[j] = r.VersionKey
		}
		hits[i].Versions = keys
		latest[i] = group[len(group)-1].ID
	}
	var full []dbVersion
	if err := tx.NewSelect().Model(&full).ExcludeColumn("nuspec_xml").
		Where("id IN (?)", bun.List(latest)).Scan(ctx); err != nil {
		return err
	}
	byID := make(map[string]nugetpackage.Version, len(full))
	for _, r := range full {
		byID[r.ID] = r.toDomain()
	}
	for i := range hits {
		hits[i].Latest = byID[latest[i]]
	}
	return nil
}
