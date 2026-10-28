package postgres_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

// customHost is a hostname outside the base domain that no other test run
// has used.
func customHost(label string) string {
	return label + "." + uniq("acme") + ".example.org"
}

func hostnames(t *testing.T, e env, tenantID, registryID string) []registries.RegistryHostname {
	t.Helper()
	got, err := e.store.ListHostnames(context.Background(), tenantID, registryID)
	if err != nil {
		t.Fatalf("ListHostnames: %v", err)
	}
	return got
}

func TestCreateWritesPlatformHostname(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)

	r, err := e.store.Create(ctx, hostMirror(tenantID, ecosystem.Docker, uniq("img")))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	got := hostnames(t, e, tenantID, r.ID)
	if len(got) != 1 || got[0].Hostname != r.Hostname || got[0].Kind != registries.HostnamePlatform || !got[0].Primary {
		t.Fatalf("hostnames = %+v, want the platform host %q as primary", got, r.Hostname)
	}
	if found, err := e.store.FindByHostname(ctx, r.Hostname); err != nil || found.ID != r.ID {
		t.Errorf("FindByHostname = %+v, %v", found, err)
	}

	// A path-addressed registry has no hosts, and cannot be given one.
	p, err := e.store.Create(ctx, mirror(tenantID, ecosystem.NPM, uniq("npm")))
	if err != nil {
		t.Fatal(err)
	}
	if got := hostnames(t, e, tenantID, p.ID); len(got) != 0 {
		t.Errorf("path-addressed registry has hosts: %+v", got)
	}
	withHost := mirror(tenantID, ecosystem.NPM, uniq("npm"))
	withHost.CustomHostname = customHost("npm")
	if _, err := e.store.Create(ctx, withHost); !errors.Is(err, registries.ErrInvalid) {
		t.Errorf("custom hostname on npm: got %v, want ErrInvalid", err)
	}
}

func TestCreateWithCustomHostname(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)

	in := hostMirror(tenantID, ecosystem.Docker, uniq("img"))
	in.CustomHostname = "Docker." + strings.ToUpper(uniq("acme")) + ".example.org"
	r, err := e.store.Create(ctx, in)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	custom := registries.NormalizeHostname(in.CustomHostname)
	if r.Hostname != custom {
		t.Fatalf("Hostname = %q, want the custom host %q", r.Hostname, custom)
	}
	got := hostnames(t, e, tenantID, r.ID)
	if len(got) != 2 || got[0].Hostname != custom || !got[0].Primary || got[1].Kind != registries.HostnamePlatform || got[1].Primary {
		t.Fatalf("hostnames = %+v", got)
	}
	// Every host reaches the registry.
	for _, h := range []string{custom, got[1].Hostname} {
		if found, err := e.store.FindByHostname(ctx, h); err != nil || found.ID != r.ID || found.Hostname != custom {
			t.Errorf("FindByHostname(%q) = %+v, %v", h, found, err)
		}
	}

	bad := hostMirror(tenantID, ecosystem.Docker, uniq("img"))
	bad.CustomHostname = "acme.com"
	if _, err := e.store.Create(ctx, bad); !errors.Is(err, registries.ErrInvalidHostname) {
		t.Errorf("registrable domain: got %v, want ErrInvalidHostname", err)
	}
}

func TestCreateHostnameConflicts(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	t1, t2 := e.tenant(t), e.tenant(t)

	first := hostMirror(t1, ecosystem.Docker, uniq("img"))
	first.CustomHostname = customHost("docker")
	a, err := e.store.Create(ctx, first)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// Another tenant cannot take the same custom host, and the failed create
	// leaves no registry behind.
	slug := uniq("img")
	second := hostMirror(t2, ecosystem.Docker, slug)
	second.CustomHostname = a.Hostname
	if _, err := e.store.Create(ctx, second); !errors.Is(err, registries.ErrHostnameInUse) {
		t.Fatalf("same custom host: got %v, want ErrHostnameInUse", err)
	}
	if _, err := e.store.GetBySlug(ctx, t2, ecosystem.Docker, slug); !errors.Is(err, registries.ErrNotFound) {
		t.Errorf("a failed create left a registry: got %v", err)
	}

	// A platform host is a host like any other: nobody can claim it as a
	// custom one.
	platform := hostnames(t, e, t1, a.ID)[1].Hostname
	third := hostMirror(t2, ecosystem.Docker, uniq("img"))
	third.CustomHostname = platform
	if _, err := e.store.Create(ctx, third); !errors.Is(err, registries.ErrHostnameInUse) {
		t.Errorf("another registry's platform host: got %v, want ErrHostnameInUse", err)
	}

	// A custom label under the base domain holds that name against a later
	// slug: the slug's platform host would clash.
	label := uniq("held")
	holder := hostMirror(t1, ecosystem.Docker, uniq("img"))
	holder.CustomHostname = label + "." + baseDomain
	if _, err := e.store.Create(ctx, holder); err != nil {
		t.Fatalf("custom label under the base domain: %v", err)
	}
	if _, err := e.store.Create(ctx, hostMirror(t2, ecosystem.Docker, label)); !errors.Is(err, registries.ErrConflict) {
		t.Errorf("slug whose platform host is held: got %v, want ErrConflict", err)
	}
}

func TestSetPrimaryHostname(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)

	r, err := e.store.Create(ctx, hostMirror(tenantID, ecosystem.Docker, uniq("img")))
	if err != nil {
		t.Fatal(err)
	}
	platform := r.Hostname

	custom := customHost("docker")
	got, err := e.store.SetPrimaryHostname(ctx, tenantID, r.ID, strings.ToUpper(custom)+".", 0)
	if err != nil || got.Hostname != custom {
		t.Fatalf("SetPrimaryHostname = %+v, %v; want primary %q", got, err, custom)
	}
	hs := hostnames(t, e, tenantID, r.ID)
	if len(hs) != 2 || hs[0].Hostname != custom || !hs[0].Primary || hs[1].Hostname != platform || hs[1].Primary {
		t.Fatalf("hostnames = %+v", hs)
	}
	if found, err := e.store.FindByHostname(ctx, platform); err != nil || found.ID != r.ID || found.Hostname != custom {
		t.Errorf("the replaced primary stopped serving: %+v, %v", found, err)
	}

	// Setting the current primary again changes nothing.
	if again, err := e.store.SetPrimaryHostname(ctx, tenantID, r.ID, custom, 0); err != nil || !again.UpdatedAt.Equal(got.UpdatedAt) {
		t.Errorf("repeat: %+v, %v", again, err)
	}

	// Back to the platform host, and on to a second custom one.
	if got, err = e.store.SetPrimaryHostname(ctx, tenantID, r.ID, platform, 0); err != nil || got.Hostname != platform {
		t.Fatalf("back to the platform host: %+v, %v", got, err)
	}
	second := customHost("images")
	if got, err = e.store.SetPrimaryHostname(ctx, tenantID, r.ID, second, 0); err != nil || got.Hostname != second {
		t.Fatalf("second custom host: %+v, %v", got, err)
	}
	hs = hostnames(t, e, tenantID, r.ID)
	primaries := 0
	for _, h := range hs {
		if h.Primary {
			primaries++
		}
	}
	if len(hs) != 3 || primaries != 1 || hs[0].Hostname != second {
		t.Fatalf("hostnames = %+v, want 3 hosts with %q the only primary", hs, second)
	}
	stored, err := e.store.Get(ctx, tenantID, r.ID)
	if err != nil || stored.Hostname != second {
		t.Errorf("registries.hostname = %q, %v; want %q", stored.Hostname, err, second)
	}
}

func TestSwitchPrimaryHostnameNeverClaims(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)

	r, err := e.store.Create(ctx, hostMirror(tenantID, ecosystem.Docker, uniq("img")))
	if err != nil {
		t.Fatal(err)
	}
	platform := r.Hostname
	custom := customHost("docker")
	if _, err := e.store.SetPrimaryHostname(ctx, tenantID, r.ID, custom, 0); err != nil {
		t.Fatal(err)
	}

	// A held host becomes the primary.
	if got, err := e.store.SwitchPrimaryHostname(ctx, tenantID, r.ID, platform); err != nil || got.Hostname != platform {
		t.Fatalf("switch to the held platform host: %+v, %v", got, err)
	}
	if got, err := e.store.SwitchPrimaryHostname(ctx, tenantID, r.ID, custom); err != nil || got.Hostname != custom {
		t.Fatalf("switch to the held custom host: %+v, %v", got, err)
	}

	// A name the registry does not hold is not claimed, and neither is one it
	// released.
	if _, err := e.store.SwitchPrimaryHostname(ctx, tenantID, r.ID, customHost("other")); !errors.Is(err, registries.ErrHostnameNotHeld) {
		t.Errorf("unheld name: got %v, want ErrHostnameNotHeld", err)
	}
	if _, err := e.store.SwitchPrimaryHostname(ctx, tenantID, r.ID, platform); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.ReleaseHostname(ctx, tenantID, custom); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.SwitchPrimaryHostname(ctx, tenantID, r.ID, custom); !errors.Is(err, registries.ErrHostnameNotHeld) {
		t.Errorf("released name: got %v, want ErrHostnameNotHeld", err)
	}
	if hs := hostnames(t, e, tenantID, r.ID); len(hs) != 1 || hs[0].Hostname != platform {
		t.Errorf("hostnames = %+v, want only the platform host", hs)
	}
}

func TestSetPrimaryHostnameRefusals(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	t1, t2 := e.tenant(t), e.tenant(t)

	r, err := e.store.Create(ctx, hostMirror(t1, ecosystem.Docker, uniq("img")))
	if err != nil {
		t.Fatal(err)
	}
	held := hostMirror(t2, ecosystem.Docker, uniq("img"))
	held.CustomHostname = customHost("docker")
	other, err := e.store.Create(ctx, held)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := e.store.SetPrimaryHostname(ctx, t1, r.ID, other.Hostname, 0); !errors.Is(err, registries.ErrHostnameInUse) {
		t.Errorf("host of another registry: got %v, want ErrHostnameInUse", err)
	}
	if _, err := e.store.SetPrimaryHostname(ctx, t1, r.ID, "acme.com", 0); !errors.Is(err, registries.ErrInvalidHostname) {
		t.Errorf("invalid host: got %v, want ErrInvalidHostname", err)
	}
	if _, err := e.store.SetPrimaryHostname(ctx, t2, r.ID, customHost("x"), 0); !errors.Is(err, registries.ErrNotFound) {
		t.Errorf("another tenant's registry: got %v, want ErrNotFound", err)
	}
	if _, err := e.store.ListHostnames(ctx, t2, r.ID); !errors.Is(err, registries.ErrNotFound) {
		t.Errorf("ListHostnames across tenants: got %v, want ErrNotFound", err)
	}

	p, err := e.store.Create(ctx, mirror(t1, ecosystem.NPM, uniq("npm")))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.SetPrimaryHostname(ctx, t1, p.ID, customHost("npm"), 0); !errors.Is(err, registries.ErrInvalid) {
		t.Errorf("path-addressed registry: got %v, want ErrInvalid", err)
	}

	// Nothing above changed the registry.
	if got := hostnames(t, e, t1, r.ID); len(got) != 1 || got[0].Hostname != r.Hostname {
		t.Errorf("hostnames after refusals = %+v", got)
	}
}

func TestSetPrimaryHostnameConcurrentClaim(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)

	const n = 6
	regs := make([]registries.Registry, n)
	for i := range regs {
		r, err := e.store.Create(ctx, hostMirror(tenantID, ecosystem.Docker, uniq("img")))
		if err != nil {
			t.Fatal(err)
		}
		regs[i] = r
	}
	contested := customHost("docker")

	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		won  int
		errs []error
	)
	for _, r := range regs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := e.store.SetPrimaryHostname(ctx, tenantID, r.ID, contested, 0)
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				won++
			} else {
				errs = append(errs, err)
			}
		}()
	}
	wg.Wait()
	if won != 1 {
		t.Fatalf("%d registries claimed one host, want exactly 1", won)
	}
	for _, err := range errs {
		if !errors.Is(err, registries.ErrHostnameInUse) {
			t.Errorf("loser got %v, want ErrHostnameInUse", err)
		}
	}
}

func TestRegistriesHostnameFollowsThePrimaryInDB(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)

	r, err := e.store.Create(ctx, hostMirror(tenantID, ecosystem.Docker, uniq("img")))
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.db.ExecContext(ctx, "UPDATE registries SET hostname = ? WHERE id = ?", customHost("rogue"), r.ID)
	if err == nil || !strings.Contains(err.Error(), "primary hostname") {
		t.Errorf("pointing registries.hostname at a host it does not hold: got %v", err)
	}

	// A registry never lacks exactly one primary host.
	var broken int
	err = e.db.NewRaw(`SELECT count(*) FROM registries r WHERE r.addressing = 'hostname'
		AND (SELECT count(*) FROM registry_hostnames h WHERE h.registry_id = r.id AND h.is_primary) <> 1`).Scan(ctx, &broken)
	if err != nil || broken != 0 {
		t.Errorf("registries without exactly one primary host: %d, %v", broken, err)
	}
}
