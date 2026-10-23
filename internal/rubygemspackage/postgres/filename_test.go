package postgres_test

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	"github.com/kurra-dev/kurra/internal/rubygemspackage"
)

func (f fixture) newRegistry(t *testing.T, slug string) string {
	t.Helper()
	r, err := registriespg.New(f.db, "").Create(context.Background(), registries.Registry{
		TenantID: f.tenant, Ecosystem: ecosystem.RubyGems, Kind: registries.KindHosted, Slug: slug, DisplayName: slug,
	})
	if err != nil {
		t.Fatalf("create registry: %v", err)
	}
	return r.ID
}

func (f fixture) publish(registryID, name, version, platform string) error {
	_, _, err := f.store.PublishVersion(context.Background(), f.tenant, registryID, name, testVersion(version, platform), ok)
	return err
}

// gem "foo-1" 2.0 and gem "foo" 1-2.0 both download as foo-1-2.0.gem: the second
// claim is refused, in either order.
func TestStore_FilenameCollisionAcrossGems(t *testing.T) {
	f := newFixture(t)
	if err := f.publish(f.a, "foo-1", "2.0", "ruby"); err != nil {
		t.Fatalf("claim foo-1 2.0: %v", err)
	}
	if err := f.publish(f.a, "foo", "1-2.0", "ruby"); !errors.Is(err, rubygemspackage.ErrFilenameTaken) {
		t.Fatalf("second claim: err = %v, want ErrFilenameTaken", err)
	}
	nv, err := f.store.GetByFilename(context.Background(), f.tenant, f.a, "foo-1-2.0.gem")
	if err != nil || nv.Name != "foo-1" {
		t.Fatalf("GetByFilename = %q, %v; want the first claimant", nv.Name, err)
	}

	// The other order, in another registry, and the same names in a different
	// registry are independent.
	if err := f.publish(f.b, "foo", "1-2.0", "ruby"); err != nil {
		t.Fatalf("claim foo 1-2.0: %v", err)
	}
	if err := f.publish(f.b, "foo-1", "2.0", "ruby"); !errors.Is(err, rubygemspackage.ErrFilenameTaken) {
		t.Fatalf("reverse order: err = %v, want ErrFilenameTaken", err)
	}
}

// One gem can collide with itself: version 1.0-x86 on platform linux and
// version 1.0 on platform x86-linux.
func TestStore_FilenameCollisionWithinOneGem(t *testing.T) {
	f := newFixture(t)
	if err := f.publish(f.a, "foo", "1.0-x86", "linux"); err != nil {
		t.Fatal(err)
	}
	if err := f.publish(f.a, "foo", "1.0", "x86-linux"); !errors.Is(err, rubygemspackage.ErrFilenameTaken) {
		t.Fatalf("err = %v, want ErrFilenameTaken", err)
	}
}

// A file name stays taken after its version is yanked or purged, and a restore
// cannot bring back a second holder of it.
func TestStore_FilenameTakenSurvivesYankAndPurge(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if err := f.publish(f.a, "foo-1", "2.0", "ruby"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, "foo-1", "2.0", "ruby", "user-1", "bad"); err != nil {
		t.Fatal(err)
	}
	if err := f.publish(f.a, "foo", "1-2.0", "ruby"); !errors.Is(err, rubygemspackage.ErrFilenameTaken) {
		t.Fatalf("after a yank: err = %v, want ErrFilenameTaken", err)
	}
	if _, _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, "foo-1", "2.0", "ruby", "user-1", nil); err != nil {
		t.Fatal(err)
	}
	if err := f.publish(f.a, "foo", "1-2.0", "ruby"); !errors.Is(err, rubygemspackage.ErrFilenameTaken) {
		t.Fatalf("after a purge: err = %v, want ErrFilenameTaken", err)
	}
}

// A claim that is abandoned, or reaped, gives its file name back.
func TestStore_FilenameFreedByAnAbandonedOrReapedClaim(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	failing := func(context.Context) error { return errors.New("blob write failed") }
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, "foo-1", testVersion("2.0", "ruby"), failing); err == nil {
		t.Fatal("a failing store published")
	}
	if err := f.publish(f.a, "foo", "1-2.0", "ruby"); err != nil {
		t.Fatalf("claim after an abandoned one: %v", err)
	}

	f.crash(t, f.a, "bar-1", "2.0", "stale")
	if _, err := f.db.NewRaw("UPDATE rubygems_package_versions SET pending_since = now() - interval '1 hour' WHERE registry_id = ? AND state = 'pending'", f.a).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if err := f.publish(f.a, "bar", "1-2.0", "ruby"); !errors.Is(err, rubygemspackage.ErrFilenameTaken) {
		t.Fatalf("while the crashed claim stands: err = %v, want ErrFilenameTaken", err)
	}
	cutoff := time.Now().Add(-15 * time.Minute)
	claims, err := f.store.ListStalePending(ctx, cutoff, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range claims {
		if c.RegistryID == f.a {
			if reaped, err := f.store.ReapPending(ctx, c, cutoff, nil); err != nil || !reaped {
				t.Fatalf("ReapPending = %v, %v", reaped, err)
			}
		}
	}
	if err := f.publish(f.a, "bar", "1-2.0", "ruby"); err != nil {
		t.Fatalf("claim after the reaper: %v", err)
	}
}

// A refused first push of a gem leaves no gem row, so the name stays free.
func TestStore_ARefusedFilenameClaimLeavesNoGemRow(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if err := f.publish(f.a, "foo-1", "2.0", "ruby"); err != nil {
		t.Fatal(err)
	}
	if err := f.publish(f.a, "foo", "1-2.0", "ruby"); !errors.Is(err, rubygemspackage.ErrFilenameTaken) {
		t.Fatalf("err = %v, want ErrFilenameTaken", err)
	}
	if _, _, err := f.store.ListVersions(ctx, f.tenant, f.a, "foo"); !errors.Is(err, rubygemspackage.ErrNotFound) {
		t.Fatalf("ListVersions(foo) = %v, want ErrNotFound", err)
	}
	if err := f.publish(f.a, "foo", "3.0", "ruby"); err != nil {
		t.Fatalf("claim foo 3.0: %v", err)
	}
}

// Pushing a version again keeps its own error.
func TestStore_ARepushIsStillVersionExists(t *testing.T) {
	f := newFixture(t)
	if err := f.publish(f.a, "foo", "1.0", "ruby"); err != nil {
		t.Fatal(err)
	}
	if err := f.publish(f.a, "foo", "1.0", "ruby"); !errors.Is(err, rubygemspackage.ErrVersionExists) {
		t.Fatalf("repush: err = %v, want ErrVersionExists", err)
	}
}

// File names compare ignoring case, and a download matches exactly.
func TestStore_FilenameCaseVariants(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if err := f.publish(f.a, "Foo-1", "2.0", "ruby"); err != nil {
		t.Fatal(err)
	}
	if err := f.publish(f.a, "foo", "1-2.0", "ruby"); !errors.Is(err, rubygemspackage.ErrFilenameTaken) {
		t.Fatalf("err = %v, want ErrFilenameTaken", err)
	}
	nv, err := f.store.GetByFilename(ctx, f.tenant, f.a, "Foo-1-2.0.gem")
	if err != nil || nv.Name != "Foo-1" {
		t.Fatalf("GetByFilename(Foo-1-2.0.gem) = %q, %v", nv.Name, err)
	}
	if _, err := f.store.GetByFilename(ctx, f.tenant, f.a, "foo-1-2.0.gem"); !errors.Is(err, rubygemspackage.ErrNotFound) {
		t.Fatalf("GetByFilename(foo-1-2.0.gem) = %v, want ErrNotFound", err)
	}
}

// Two pushes racing for one file name: exactly one wins.
func TestStore_ConcurrentFilenameClaimsHaveOneWinner(t *testing.T) {
	f := newFixture(t)
	for i := range 20 {
		reg := f.newRegistry(t, "race"+strconv.Itoa(i))
		var wg sync.WaitGroup
		errs := make([]error, 2)
		start := make(chan struct{})
		for j, c := range []struct{ name, version string }{{"foo-1", "2.0"}, {"foo", "1-2.0"}} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				errs[j] = f.publish(reg, c.name, c.version, "ruby")
			}()
		}
		close(start)
		wg.Wait()
		wins := 0
		for _, err := range errs {
			switch {
			case err == nil:
				wins++
			case !errors.Is(err, rubygemspackage.ErrFilenameTaken):
				t.Fatalf("round %d: unexpected error %v", i, err)
			}
		}
		if wins != 1 {
			t.Fatalf("round %d: %d winners (%v)", i, wins, errs)
		}
	}
}

// A row's stored file name is always name-version[-platform].gem, whatever
// state it passes through.
func TestStore_StoredFilenameMatchesTheRowThroughItsLifecycle(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	check := func() {
		t.Helper()
		var bad []string
		err := f.db.NewRaw(`SELECT v.filename FROM rubygems_package_versions v JOIN rubygems_packages p ON p.id = v.package_id
			WHERE v.registry_id = ? AND v.filename <>
			p.name || '-' || v.version || CASE WHEN v.platform IN ('', 'ruby') THEN '' ELSE '-' || v.platform END || '.gem'`, f.a).Scan(ctx, &bad)
		if err != nil {
			t.Fatal(err)
		}
		if len(bad) != 0 {
			t.Fatalf("stored file names that do not match their rows: %v", bad)
		}
		var n int
		if err := f.db.NewRaw("SELECT count(*) FROM rubygems_package_versions WHERE registry_id = ?", f.a).Scan(ctx, &n); err != nil || n == 0 {
			t.Fatalf("no rows to check: %d, %v", n, err)
		}
	}
	for _, v := range []struct{ name, version, platform string }{
		{"foo", "1.0", "ruby"}, {"foo", "1.0", "java"}, {"foo", "2.0", "x86_64-linux"}, {"foo-bar", "1.0.0-rc1", "ruby"}, {"Mixed", "3.0", ""},
	} {
		if err := f.publish(f.a, v.name, v.version, v.platform); err != nil {
			t.Fatal(err)
		}
	}
	check()
	if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, "foo", "1.0", "java", "user-1", "x"); err != nil {
		t.Fatal(err)
	}
	check()
	if _, _, err := f.store.RestoreVersion(ctx, f.tenant, f.a, "foo", "1.0", "java", time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	check()
	if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, "foo", "2.0", "x86_64-linux", "user-1", "x"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, "foo", "2.0", "x86_64-linux", "user-1", nil); err != nil {
		t.Fatal(err)
	}
	check()
}
