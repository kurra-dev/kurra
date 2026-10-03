package postgres_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/nugetpackage"
)

// Every publish, list change and deprecation change bumps the package's
// revision and moves updated_at forward; a call that changes nothing does not,
// and a refused or failed push does not either.
func TestStore_RevisionFollowsEveryChange(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	pkg, v, err := f.store.PublishVersion(ctx, f.tenant, f.a, "Rev.Pkg", testVersion(t, "1.0.0"), ok)
	if err != nil {
		t.Fatalf("PublishVersion: %v", err)
	}
	if pkg.Revision != 2 {
		t.Errorf("revision after the first publish = %d, want 2 (the claim row starts at 1)", pkg.Revision)
	}
	if v.PublishedAt.IsZero() || v.PublishedAt.Before(v.CreatedAt) {
		t.Errorf("published_at = %v, created_at = %v: published must not precede the claim", v.PublishedAt, v.CreatedAt)
	}

	rev := func() nugetpackage.Package {
		t.Helper()
		p, err := f.store.GetPackage(ctx, f.tenant, f.a, "REV.pkg")
		if err != nil {
			t.Fatalf("GetPackage: %v", err)
		}
		return p
	}
	prev := rev()

	// A refused duplicate, and a push whose write fails, change nothing.
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, "Rev.Pkg", testVersion(t, "1.0"), ok); !errors.Is(err, nugetpackage.ErrVersionExists) {
		t.Fatalf("duplicate: %v", err)
	}
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, "Rev.Pkg", testVersion(t, "2.0.0"), func(context.Context) error { return errors.New("write failed") }); err == nil {
		t.Fatal("a failing write succeeded")
	}
	if got := rev(); got.Revision != prev.Revision || !got.UpdatedAt.Equal(prev.UpdatedAt) {
		t.Errorf("a refused or failed push changed the package: %+v -> %+v", prev, got)
	}

	// Each real change moves the revision and updated_at, by a second at least.
	steps := []struct {
		name    string
		do      func() (bool, error)
		changed bool
	}{
		{"unlist", func() (bool, error) {
			_, c, err := f.store.SetListed(ctx, f.tenant, f.a, "rev.pkg", "1", false)
			return c, err
		}, true},
		{"unlist again", func() (bool, error) {
			_, c, err := f.store.SetListed(ctx, f.tenant, f.a, "rev.pkg", "1", false)
			return c, err
		}, false},
		{"relist", func() (bool, error) {
			_, c, err := f.store.SetListed(ctx, f.tenant, f.a, "rev.pkg", "1.0.0", true)
			return c, err
		}, true},
		{"deprecate", func() (bool, error) {
			_, c, err := f.store.SetDeprecation(ctx, f.tenant, f.a, "rev.pkg", "1.0.0", &nugetpackage.Deprecation{Reasons: []string{"Legacy"}, Message: "old", AlternateID: "New.Pkg", AlternateRange: "[2.0.0,)"})
			return c, err
		}, true},
		{"deprecate the same", func() (bool, error) {
			_, c, err := f.store.SetDeprecation(ctx, f.tenant, f.a, "rev.pkg", "1.0.0", &nugetpackage.Deprecation{Reasons: []string{"Legacy"}, Message: "old", AlternateID: "New.Pkg", AlternateRange: "[2.0.0,)"})
			return c, err
		}, false},
		{"undeprecate", func() (bool, error) {
			_, c, err := f.store.SetDeprecation(ctx, f.tenant, f.a, "rev.pkg", "1.0.0", nil)
			return c, err
		}, true},
		{"undeprecate again", func() (bool, error) {
			_, c, err := f.store.SetDeprecation(ctx, f.tenant, f.a, "rev.pkg", "1.0.0", nil)
			return c, err
		}, false},
	}
	for _, s := range steps {
		before := rev()
		changed, err := s.do()
		if err != nil {
			t.Fatalf("%s: %v", s.name, err)
		}
		after := rev()
		if changed != s.changed {
			t.Errorf("%s: changed = %v, want %v", s.name, changed, s.changed)
		}
		if s.changed {
			if after.Revision != before.Revision+1 || after.UpdatedAt.Before(before.UpdatedAt.Add(time.Second)) {
				t.Errorf("%s: package went %+v -> %+v, want the revision up by one and updated_at at least a second on", s.name, before, after)
			}
		} else if after.Revision != before.Revision || !after.UpdatedAt.Equal(before.UpdatedAt) {
			t.Errorf("%s changed nothing but moved the package: %+v -> %+v", s.name, before, after)
		}
	}
}

// A deprecation is stored on the version, survives a read, and clearing it
// leaves none; it is scoped like every other change.
func TestStore_Deprecation(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, "Dep.Pkg", testVersion(t, "1.0.0"), ok); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, "Dep.Pkg", testVersion(t, "2.0.0"), ok); err != nil {
		t.Fatal(err)
	}
	want := &nugetpackage.Deprecation{Reasons: []string{"CriticalBugs", "Other"}, Message: "do not use", AlternateID: "Other.Pkg"}
	if _, changed, err := f.store.SetDeprecation(ctx, f.tenant, f.a, "dep.pkg", "1", want); err != nil || !changed {
		t.Fatalf("SetDeprecation = changed %v, %v", changed, err)
	}
	_, got, err := f.store.GetVersion(ctx, f.tenant, f.a, "Dep.Pkg", "1.0.0")
	if err != nil || !reflect.DeepEqual(got.Deprecation, want) {
		t.Fatalf("GetVersion deprecation = %+v, %v; want %+v", got.Deprecation, err, want)
	}
	// The other version is untouched, and so is the same package in another
	// registry and another tenant's view of this one.
	if _, other, err := f.store.GetVersion(ctx, f.tenant, f.a, "Dep.Pkg", "2.0.0"); err != nil || other.Deprecation != nil {
		t.Errorf("an untouched version has a deprecation: %+v, %v", other.Deprecation, err)
	}
	if _, _, err := f.store.SetDeprecation(ctx, f.tenant, f.b, "dep.pkg", "1.0.0", want); !errors.Is(err, nugetpackage.ErrNotFound) {
		t.Errorf("deprecating in another registry: %v", err)
	}
	if _, _, err := f.store.SetDeprecation(ctx, "00000000-0000-0000-0000-0000000000f1", f.a, "dep.pkg", "1.0.0", want); !errors.Is(err, nugetpackage.ErrNotFound) {
		t.Errorf("deprecating through another tenant: %v", err)
	}
	if _, _, err := f.store.SetDeprecation(ctx, f.tenant, f.a, "dep.pkg", "9.9.9", want); !errors.Is(err, nugetpackage.ErrNotFound) {
		t.Errorf("deprecating an unknown version: %v", err)
	}
	if _, _, err := f.store.SetDeprecation(ctx, f.tenant, f.a, "dep.pkg", "not a version", want); !errors.Is(err, nugetpackage.ErrNotFound) {
		t.Errorf("deprecating a malformed version: %v", err)
	}

	if _, changed, err := f.store.SetDeprecation(ctx, f.tenant, f.a, "dep.pkg", "1.0.0", nil); err != nil || !changed {
		t.Fatalf("clear = changed %v, %v", changed, err)
	}
	if _, got, _ := f.store.GetVersion(ctx, f.tenant, f.a, "dep.pkg", "1.0.0"); got.Deprecation != nil {
		t.Errorf("a cleared deprecation is still set: %+v", got.Deprecation)
	}
}

// GetPackage reads the row alone and is scoped to the registry and tenant.
func TestStore_GetPackageScoping(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, "Scoped.Pkg", testVersion(t, "1.0.0"), ok); err != nil {
		t.Fatal(err)
	}
	if p, err := f.store.GetPackage(ctx, f.tenant, f.a, "SCOPED.pkg"); err != nil || p.DisplayID != "Scoped.Pkg" {
		t.Errorf("GetPackage = %+v, %v", p, err)
	}
	if _, err := f.store.GetPackage(ctx, f.tenant, f.b, "scoped.pkg"); !errors.Is(err, nugetpackage.ErrNotFound) {
		t.Errorf("another registry's GetPackage: %v", err)
	}
	if _, err := f.store.GetPackage(ctx, "00000000-0000-0000-0000-0000000000f1", f.a, "scoped.pkg"); !errors.Is(err, nugetpackage.ErrNotFound) {
		t.Errorf("another tenant's GetPackage: %v", err)
	}
}
