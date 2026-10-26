package postgres_test

import (
	"context"
	"errors"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/planlimit"
	"github.com/kurra-dev/kurra/internal/registries"
)

func newHostRegistry(t *testing.T, e env, tenantID string) registries.Registry {
	t.Helper()
	r, err := e.store.Create(context.Background(), hostMirror(tenantID, ecosystem.Docker, uniq("img")))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	return r
}

func TestSetPrimaryHostnameLimit(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	r := newHostRegistry(t, e, tenantID)
	platform := r.Hostname

	first, second, third := customHost("a"), customHost("b"), customHost("c")
	for _, h := range []string{first, second} {
		if _, err := e.store.SetPrimaryHostname(ctx, tenantID, r.ID, h, 2); err != nil {
			t.Fatalf("within the limit: %v", err)
		}
	}
	var le *planlimit.Error
	if _, err := e.store.SetPrimaryHostname(ctx, tenantID, r.ID, third, 2); !errors.As(err, &le) || le.Resource != planlimit.RegistryHostnames || le.Limit != 2 || le.Used != 2 {
		t.Fatalf("a third custom host: got %v, want a registry_hostnames limit error", err)
	}
	if got := hostnames(t, e, tenantID, r.ID); len(got) != 3 {
		t.Errorf("the refused host was added: %+v", got)
	}

	// Switching among hosts the registry already holds adds nothing, and the
	// platform host is free.
	for _, h := range []string{first, platform, second} {
		if _, err := e.store.SetPrimaryHostname(ctx, tenantID, r.ID, h, 2); err != nil {
			t.Errorf("switching to %q at the limit: %v", h, err)
		}
	}

	// Releasing one makes room.
	if _, err := e.store.ReleaseHostname(ctx, tenantID, first); err != nil {
		t.Fatalf("ReleaseHostname: %v", err)
	}
	if _, err := e.store.SetPrimaryHostname(ctx, tenantID, r.ID, third, 2); err != nil {
		t.Errorf("after a release: %v", err)
	}
}

func TestReleaseHostnameOutsideBaseDomain(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	t1, t2 := e.tenant(t), e.tenant(t)
	r := newHostRegistry(t, e, t1)
	platform := r.Hostname

	old := customHost("old")
	if _, err := e.store.SetPrimaryHostname(ctx, t1, r.ID, old, 0); err != nil {
		t.Fatal(err)
	}
	// The primary and the platform host cannot go.
	if _, err := e.store.ReleaseHostname(ctx, t1, old); !errors.Is(err, registries.ErrHostnamePrimary) {
		t.Errorf("release the primary: got %v, want ErrHostnamePrimary", err)
	}
	if _, err := e.store.ReleaseHostname(ctx, t1, platform); !errors.Is(err, registries.ErrHostnamePlatform) {
		t.Errorf("release the platform host: got %v, want ErrHostnamePlatform", err)
	}
	if _, err := e.store.SetPrimaryHostname(ctx, t1, r.ID, customHost("new"), 0); err != nil {
		t.Fatal(err)
	}

	if _, err := e.store.ReleaseHostname(ctx, t2, old); !errors.Is(err, registries.ErrNotFound) {
		t.Errorf("another tenant's release: got %v, want ErrNotFound", err)
	}
	got, err := e.store.ReleaseHostname(ctx, t1, old)
	if err != nil || got.ID != r.ID {
		t.Fatalf("ReleaseHostname = %+v, %v", got, err)
	}
	if _, err := e.store.FindByHostname(ctx, old); !errors.Is(err, registries.ErrNotFound) {
		t.Errorf("a released host still serves: got %v", err)
	}
	if _, err := e.store.ReleaseHostname(ctx, t1, old); !errors.Is(err, registries.ErrNotFound) {
		t.Errorf("releasing twice: got %v, want ErrNotFound", err)
	}

	// A host outside the base domain is free for anyone afterwards: whoever
	// owns the domain decides.
	other := newHostRegistry(t, e, t2)
	if _, err := e.store.SetPrimaryHostname(ctx, t2, other.ID, old, 0); err != nil {
		t.Errorf("claim by another tenant after release: %v", err)
	}
}

func TestReleaseHostnameUnderBaseDomainStaysReserved(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	t1, t2 := e.tenant(t), e.tenant(t)
	a, b := newHostRegistry(t, e, t1), newHostRegistry(t, e, t1)
	other := newHostRegistry(t, e, t2)

	label := uniq("lbl") + "." + baseDomain
	if _, err := e.store.SetPrimaryHostname(ctx, t1, a.ID, label, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.SetPrimaryHostname(ctx, t1, a.ID, a.Hostname, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.ReleaseHostname(ctx, t1, label); err != nil {
		t.Fatalf("ReleaseHostname: %v", err)
	}
	if _, err := e.store.FindByHostname(ctx, label); !errors.Is(err, registries.ErrNotFound) {
		t.Errorf("a released host still serves: got %v", err)
	}
	for _, h := range hostnames(t, e, t1, a.ID) {
		if h.Hostname == label {
			t.Errorf("a released host is listed: %+v", h)
		}
	}

	// Credentials clients still send to the name must not reach another tenant.
	if _, err := e.store.SetPrimaryHostname(ctx, t2, other.ID, label, 0); !errors.Is(err, registries.ErrHostnameInUse) {
		t.Errorf("another tenant claims a released label: got %v, want ErrHostnameInUse", err)
	}
	dup := hostMirror(t2, ecosystem.Docker, uniq("img"))
	dup.CustomHostname = label
	if _, err := e.store.Create(ctx, dup); !errors.Is(err, registries.ErrHostnameInUse) {
		t.Errorf("another tenant creates with a released label: got %v, want ErrHostnameInUse", err)
	}

	// The tenant may take it back, on any of its registries.
	got, err := e.store.SetPrimaryHostname(ctx, t1, b.ID, label, 0)
	if err != nil || got.Hostname != label {
		t.Fatalf("the tenant's own re-claim: %+v, %v", got, err)
	}
	if found, err := e.store.FindByHostname(ctx, label); err != nil || found.ID != b.ID {
		t.Errorf("FindByHostname after re-claim = %+v, %v; want registry %s", found, err, b.ID)
	}
}

func TestListHostnamesFor(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	t1, t2 := e.tenant(t), e.tenant(t)
	a, b := newHostRegistry(t, e, t1), newHostRegistry(t, e, t1)
	p, err := e.store.Create(ctx, mirror(t1, ecosystem.NPM, uniq("npm")))
	if err != nil {
		t.Fatal(err)
	}
	custom := customHost("docker")
	if _, err := e.store.SetPrimaryHostname(ctx, t1, a.ID, custom, 0); err != nil {
		t.Fatal(err)
	}

	got, err := e.store.ListHostnamesFor(ctx, t1, []string{a.ID, b.ID, p.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || len(got[a.ID]) != 2 || got[a.ID][0].Hostname != custom || len(got[b.ID]) != 1 {
		t.Errorf("ListHostnamesFor = %+v", got)
	}
	if other, err := e.store.ListHostnamesFor(ctx, t2, []string{a.ID}); err != nil || len(other) != 0 {
		t.Errorf("another tenant sees hosts: %+v, %v", other, err)
	}
	if none, err := e.store.ListHostnamesFor(ctx, t1, nil); err != nil || len(none) != 0 {
		t.Errorf("no ids: %+v, %v", none, err)
	}
}
