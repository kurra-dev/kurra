package postgres

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/homebrewpackage"
)

// connect opens a migrated database and empties the homebrew tables: the
// tests own them, and the map is rebuilt by its job.
func connect(t *testing.T) (*Store, *bun.DB) {
	t.Helper()
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	reset := func() {
		if _, err := database.ExecContext(ctx, `TRUNCATE homebrew_bottle_tags, homebrew_bottles, homebrew_bottle_conflicts,
			homebrew_formulae, homebrew_index_tags, homebrew_index_bodies, homebrew_metadata_generation`); err != nil {
			t.Fatalf("truncate: %v", err)
		}
	}
	reset()
	t.Cleanup(reset)
	return New(database), database
}

func digest(n int) string { return fmt.Sprintf("sha256:%064x", n) }

func scheme(n int) *int { return &n }

func row(n int, formula, version string) homebrewpackage.BottleRow {
	return homebrewpackage.BottleRow{
		Digest: digest(n), Repository: homebrewpackage.Repository(formula), Formula: formula, Version: version,
		Source: homebrewpackage.SourceIndex, Tags: []string{"arm64_sonoma"},
	}
}

type storedRow struct {
	Formula       string `bun:"formula"`
	Version       string `bun:"version"`
	Revision      int    `bun:"revision"`
	License       *string
	VersionScheme *int
	Source        string `bun:"source"`
}

func readRow(t *testing.T, database *bun.DB, d string) storedRow {
	t.Helper()
	var r storedRow
	if err := database.NewRaw(`SELECT formula, version, revision, license, version_scheme, source FROM homebrew_bottles WHERE digest = ?`, d).
		Scan(context.Background(), &r.Formula, &r.Version, &r.Revision, &r.License, &r.VersionScheme, &r.Source); err != nil {
		t.Fatalf("read %s: %v", d, err)
	}
	return r
}

func tagsOf(t *testing.T, database *bun.DB, d string) []string {
	t.Helper()
	var tags []string
	if err := database.NewRaw(`SELECT bottle_tag FROM homebrew_bottle_tags WHERE digest = ? ORDER BY bottle_tag`, d).Scan(context.Background(), &tags); err != nil {
		t.Fatal(err)
	}
	return tags
}

func TestPutBottles_FirstIdentityWins(t *testing.T) {
	s, database := connect(t)
	ctx := context.Background()

	res, err := s.PutBottles(ctx, []homebrewpackage.BottleRow{row(1, "jq", "1.8.2"), row(2, "openssl@3", "3.6.0_2")})
	if err != nil || res.Inserted != 2 || len(res.Conflicts) != 0 {
		t.Fatalf("first put = %+v, %v", res, err)
	}
	if got := readRow(t, database, digest(2)); got.Revision != 2 || got.License != nil || got.VersionScheme != nil {
		t.Errorf("index row = %+v, want revision 2 and no licence or scheme", got)
	}

	// The signed metadata agrees, adds a tag and fills what the index lacked.
	signed := row(2, "openssl@3", "3.6.0_2")
	signed.Source, signed.License, signed.VersionScheme, signed.Tags = homebrewpackage.SourceSignedMetadata, "Apache-2.0", scheme(1), []string{"arm64_tahoe"}
	// Another identity for jq's digest is a conflict.
	other := row(1, "yq", "4.0")
	res, err = s.PutBottles(ctx, []homebrewpackage.BottleRow{signed, other})
	if err != nil {
		t.Fatal(err)
	}
	if res.Inserted != 0 || res.Filled != 1 {
		t.Errorf("second put = %+v, want 0 inserted and 1 filled", res)
	}
	want := []homebrewpackage.Conflict{{Digest: digest(1), Existing: "homebrew/core/jq jq@1.8.2", Attempted: "homebrew/core/yq yq@4.0"}}
	if !slices.Equal(res.Conflicts, want) {
		t.Errorf("conflicts = %+v, want %+v", res.Conflicts, want)
	}
	got := readRow(t, database, digest(2))
	if got.License == nil || *got.License != "Apache-2.0" || got.VersionScheme == nil || *got.VersionScheme != 1 || got.Source != homebrewpackage.SourceIndex {
		t.Errorf("filled row = %+v", got)
	}
	if tags := tagsOf(t, database, digest(2)); !slices.Equal(tags, []string{"arm64_sonoma", "arm64_tahoe"}) {
		t.Errorf("tags = %v", tags)
	}
	if got := readRow(t, database, digest(1)); got.Formula != "jq" {
		t.Errorf("jq's digest now names %q", got.Formula)
	}
	if tags := tagsOf(t, database, digest(1)); !slices.Equal(tags, []string{"arm64_sonoma"}) {
		t.Errorf("a conflicting row added tags: %v", tags)
	}
	var n int
	if err := database.NewRaw(`SELECT count(*) FROM homebrew_bottle_conflicts WHERE digest = ?`, digest(1)).Scan(ctx, &n); err != nil || n != 1 {
		t.Errorf("conflict rows = %d, %v", n, err)
	}

	// A filled value is never overwritten.
	again := signed
	again.License, again.VersionScheme = "MIT", scheme(2)
	if res, err := s.PutBottles(ctx, []homebrewpackage.BottleRow{again}); err != nil || res.Filled != 0 {
		t.Errorf("refill = %+v, %v", res, err)
	}
	if got := readRow(t, database, digest(2)); *got.License != "Apache-2.0" || *got.VersionScheme != 1 {
		t.Errorf("row after refill = %+v", got)
	}
}

func TestLookup(t *testing.T) {
	s, _ := connect(t)
	ctx := context.Background()
	signed := row(1, "openssl@3", "3.6.0_2")
	signed.License, signed.VersionScheme, signed.Source, signed.Tags = "Apache-2.0", scheme(1), homebrewpackage.SourceSignedMetadata, []string{"arm64_tahoe", "arm64_sonoma"}
	if _, err := s.PutBottles(ctx, []homebrewpackage.BottleRow{signed, row(2, "jq", "1.8.2"), row(2, "yq", "4.0")}); err != nil {
		t.Fatal(err)
	}

	got, ok, err := s.Bottle(ctx, digest(1))
	if err != nil || !ok {
		t.Fatalf("Bottle = %v, %v", ok, err)
	}
	if got.Repository != "homebrew/core/openssl/3" || got.Formula != "openssl@3" || got.Version != "3.6.0_2" || got.License != "Apache-2.0" ||
		got.VersionScheme == nil || *got.VersionScheme != 1 || !slices.Equal(got.Tags, []string{"arm64_sonoma", "arm64_tahoe"}) {
		t.Errorf("Bottle = %+v", got)
	}
	if _, ok, err := s.Bottle(ctx, digest(9)); ok || err != nil {
		t.Errorf("missing digest: %v, %v", ok, err)
	}
	// jq's digest was also listed under yq: it is refused under either.
	if _, ok, err := s.Bottle(ctx, digest(2)); ok || !errors.Is(err, homebrewpackage.ErrConflicted) {
		t.Errorf("conflicted digest: %v, %v; want ErrConflicted", ok, err)
	}

	if err := s.PutFormulae(ctx, []homebrewpackage.Formula{{Name: "openssl@3", Version: "3.6.0_2"}}); err != nil {
		t.Fatal(err)
	}
	if f, tag, ok, err := s.Formula(ctx, "homebrew/core/openssl/3"); err != nil || !ok || f != "openssl@3" || tag != "3.6.0_2" {
		t.Errorf("Formula = %q %q %v %v", f, tag, ok, err)
	}
	if _, _, ok, err := s.Formula(ctx, "homebrew/core/nope"); ok || err != nil {
		t.Errorf("unknown repository: %v, %v", ok, err)
	}
}

func TestPutBottles_ConflictWithinOneBatch(t *testing.T) {
	s, _ := connect(t)
	res, err := s.PutBottles(context.Background(), []homebrewpackage.BottleRow{row(1, "jq", "1.8.2"), row(1, "yq", "4.0"), row(1, "jq", "1.8.2")})
	if err != nil || res.Inserted != 1 || len(res.Conflicts) != 1 || res.Conflicts[0].Attempted != "homebrew/core/yq yq@4.0" {
		t.Fatalf("put = %+v, %v", res, err)
	}
}

func TestPutBottles_ManyChunks(t *testing.T) {
	s, database := connect(t)
	rows := make([]homebrewpackage.BottleRow, 2*chunk+7)
	for i := range rows {
		rows[i] = row(i+1, "f"+fmt.Sprint(i), "1.0")
	}
	res, err := s.PutBottles(context.Background(), rows)
	if err != nil || res.Inserted != len(rows) {
		t.Fatalf("put = %+v, %v", res, err)
	}
	var n int
	if err := database.NewRaw(`SELECT count(*) FROM homebrew_bottles`).Scan(context.Background(), &n); err != nil || n != len(rows) {
		t.Fatalf("rows = %d, %v", n, err)
	}
	if res, err := s.PutBottles(context.Background(), rows); err != nil || res.Inserted != 0 || res.Filled != 0 || len(res.Conflicts) != 0 {
		t.Fatalf("second put = %+v, %v", res, err)
	}
}

// Writers racing on the same digests with different identities: exactly one
// identity is kept, and every other writer reports a conflict for it.
func TestPutBottles_ConcurrentWritersAgreeOnFirst(t *testing.T) {
	s, database := connect(t)
	const writers = 6
	rows := func(w int) []homebrewpackage.BottleRow {
		out := make([]homebrewpackage.BottleRow, 50)
		for i := range out {
			out[i] = row(i+1, fmt.Sprintf("w%d", w), "1.0")
		}
		return out
	}
	results := make([]homebrewpackage.PutResult, writers)
	var wg sync.WaitGroup
	for w := range writers {
		wg.Go(func() {
			res, err := s.PutBottles(context.Background(), rows(w))
			if err != nil {
				t.Error(err)
			}
			results[w] = res
		})
	}
	wg.Wait()
	inserted, conflicts := 0, 0
	for _, r := range results {
		inserted += r.Inserted
		conflicts += len(r.Conflicts)
	}
	if inserted != 50 || conflicts != 50*(writers-1) {
		t.Fatalf("inserted %d, conflicts %d; want 50 and %d", inserted, conflicts, 50*(writers-1))
	}
	for i := range 50 {
		got := readRow(t, database, digest(i+1)).Formula
		for _, r := range results {
			for _, c := range r.Conflicts {
				if c.Digest == digest(i+1) && c.Existing != homebrewpackage.Repository(got)+" "+got+"@1.0" {
					t.Errorf("%s: conflict names %q, the map holds %q", c.Digest, c.Existing, got)
				}
			}
		}
	}
}

func TestPutFormulae(t *testing.T) {
	s, database := connect(t)
	ctx := context.Background()
	f := []homebrewpackage.Formula{{Name: "jq", Version: "1.8.2", Rebuild: 1}, {Name: "openssl@3", Version: "3.6.0_2"}}
	if err := s.PutFormulae(ctx, f); err != nil {
		t.Fatal(err)
	}
	f[0].Version, f[0].Rebuild = "1.8.3", 0
	if err := s.PutFormulae(ctx, f); err != nil {
		t.Fatal(err)
	}
	var got []struct {
		Repository string `bun:"repository"`
		Formula    string `bun:"formula"`
		CurrentTag string `bun:"current_tag"`
	}
	if err := database.NewRaw(`SELECT repository, formula, current_tag FROM homebrew_formulae ORDER BY repository`).Scan(ctx, &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Repository != "homebrew/core/jq" || got[0].CurrentTag != "1.8.3" || got[1].Repository != "homebrew/core/openssl/3" || got[1].CurrentTag != "3.6.0_2" {
		t.Errorf("formulae = %+v", got)
	}
}

func TestGeneration(t *testing.T) {
	s, _ := connect(t)
	ctx := context.Background()
	if _, ok, err := s.Generation(ctx, "formula.jws.json"); ok || err != nil {
		t.Fatalf("empty: %v, %v", ok, err)
	}
	at := time.Date(2026, 11, 6, 1, 2, 3, 0, time.UTC)
	for _, g := range []homebrewpackage.Generation{
		{ContentDigest: digest(1), ETag: `W/"a"`, VerifiedAt: at},
		{ContentDigest: digest(2), ETag: `W/"b"`, LastModified: at.Add(-time.Hour), VerifiedAt: at.Add(time.Minute)},
	} {
		if err := s.PublishGeneration(ctx, "formula.jws.json", g); err != nil {
			t.Fatal(err)
		}
		got, ok, err := s.Generation(ctx, "formula.jws.json")
		if !ok || err != nil || got.ContentDigest != g.ContentDigest || got.ETag != g.ETag ||
			!got.LastModified.Equal(g.LastModified) || !got.VerifiedAt.Equal(g.VerifiedAt) {
			t.Errorf("Generation = %+v, %v, %v; want %+v", got, ok, err, g)
		}
	}
	if err := s.PublishGeneration(ctx, "formula.jws.json", homebrewpackage.Generation{ETag: "x", VerifiedAt: at}); err == nil {
		t.Error("a generation without a content digest was stored")
	}
}

func TestSweepIndexBodies(t *testing.T) {
	s, database := connect(t)
	ctx := context.Background()
	var org, tenant, registry string
	if err := database.NewRaw(`INSERT INTO organizations (name) VALUES ('brew-sweep') RETURNING id`).Scan(ctx, &org); err != nil {
		t.Fatalf("organization: %v", err)
	}
	if err := database.NewRaw(`INSERT INTO tenants (name, slug, organization_id) VALUES ('brew-sweep', ?, ?) RETURNING id`,
		fmt.Sprintf("brew-sweep-%d", time.Now().UnixNano()), org).Scan(ctx, &tenant); err != nil {
		t.Fatalf("tenant: %v", err)
	}
	t.Cleanup(func() {
		_, _ = database.ExecContext(context.Background(), `DELETE FROM tenants WHERE id = ?`, tenant)
		_, _ = database.ExecContext(context.Background(), `DELETE FROM organizations WHERE id = ?`, org)
	})
	if err := database.NewRaw(`INSERT INTO registries (tenant_id, ecosystem, kind, slug, display_name, upstream_url, addressing)
		VALUES (?, 'homebrew', 'mirror', 'brew', 'brew', 'https://ghcr.io', 'path') RETURNING id`, tenant).Scan(ctx, &registry); err != nil {
		t.Fatalf("registry: %v", err)
	}
	old, recent := time.Now().Add(-48*time.Hour), time.Now()
	for i, at := range []time.Time{old, old, recent} {
		if _, err := database.ExecContext(ctx, `INSERT INTO homebrew_index_bodies (digest, body, created_at) VALUES (?, '{}', ?)`, digest(i+1), at); err != nil {
			t.Fatal(err)
		}
	}
	// The first is still named by a tag.
	if _, err := database.ExecContext(ctx, `INSERT INTO homebrew_index_tags (tenant_id, registry_id, repository, tag, digest, etag, fetched_at, verified_at)
		VALUES (?, ?, 'homebrew/core/jq', '1.8.2', ?, 'e', now(), now())`, tenant, registry, digest(1)); err != nil {
		t.Fatal(err)
	}
	n, err := s.SweepIndexBodies(ctx, time.Now().Add(-24*time.Hour))
	if err != nil || n != 1 {
		t.Fatalf("swept %d, %v; want 1", n, err)
	}
	var left []string
	if err := database.NewRaw(`SELECT digest FROM homebrew_index_bodies ORDER BY digest`).Scan(ctx, &left); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(left, []string{digest(1), digest(3)}) {
		t.Errorf("left %v, want the named body and the recent one", left)
	}
}
