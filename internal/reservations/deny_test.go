package reservations

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

// memReservations serves reservations by (tenant, ecosystem) and counts
// reads.
type memReservations struct {
	Store
	mu    sync.Mutex
	rows  map[[2]string][]Reservation
	calls int
	err   error
}

func (m *memReservations) ListForOrgOf(_ context.Context, tenantID string, ecosystem ecosystem.Ecosystem) ([]Reservation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls++
	return m.rows[[2]string{tenantID, string(ecosystem)}], m.err
}

func (m *memReservations) add(tenantID string, ecosystem ecosystem.Ecosystem, pattern string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.rows == nil {
		m.rows = map[[2]string][]Reservation{}
	}
	n, err := NormalizePattern(ecosystem, pattern)
	if err != nil {
		panic(err)
	}
	k := [2]string{tenantID, string(ecosystem)}
	m.rows[k] = append(m.rows[k], Reservation{NormalizedPattern: n, Ecosystem: ecosystem})
}

// memEverHosted holds names by (tenant, ecosystem, key) and counts reads.
type memEverHosted struct {
	EverHostedStore
	mu    sync.Mutex
	names map[[3]string]bool
	calls int
	err   error
}

func (m *memEverHosted) RecordPublish(_ context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name, registryID string) (EverHosted, bool, error) {
	key, err := NameKey(ecosystem, name)
	if err != nil {
		return EverHosted{}, false, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.names == nil {
		m.names = map[[3]string]bool{}
	}
	k := [3]string{tenantID, string(ecosystem), key}
	created := !m.names[k]
	m.names[k] = true
	return EverHosted{TenantID: tenantID, Ecosystem: ecosystem, Name: key, FirstRegistryID: registryID}, created, nil
}

func (m *memEverHosted) Has(_ context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name string) (bool, error) {
	key, err := NameKey(ecosystem, name)
	if err != nil {
		return false, nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls++
	return m.names[[3]string{tenantID, string(ecosystem), key}], m.err
}

// List returns the tenant's names for the ecosystem in one page.
func (m *memEverHosted) List(_ context.Context, tenantID string, f EverHostedFilter) (EverHostedPage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return EverHostedPage{}, m.err
	}
	var page EverHostedPage
	for k := range m.names {
		if k[0] == tenantID && k[1] == string(f.Ecosystem) {
			page.Records = append(page.Records, EverHosted{TenantID: tenantID, Ecosystem: ecosystem.Ecosystem(k[1]), Name: k[2]})
		}
	}
	return page, nil
}

func (m *memEverHosted) remove(tenantID string, ecosystem ecosystem.Ecosystem, name string) {
	key, _ := NameKey(ecosystem, name)
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.names, [3]string{tenantID, string(ecosystem), key})
}

func TestDeniedStatus(t *testing.T) {
	for _, e := range ecosystem.Names() {
		want := http.StatusForbidden
		if e == string(registries.NuGet) {
			want = http.StatusNotFound
		}
		if got := DeniedStatus(ecosystem.Ecosystem(e)); got != want {
			t.Errorf("DeniedStatus(%s) = %d, want %d", e, got, want)
		}
	}
}

func TestMirrorDenied(t *testing.T) {
	const tenant = "t1"
	path, host := registries.AddressingPath, registries.AddressingHostname

	tests := []struct {
		name       string
		ecosystem  ecosystem.Ecosystem
		pkg        string
		addressing registries.Addressing
		reserved   string     // pattern reserved in the organisation
		hosted     string     // name ever hosted by the tenant
		want       DenyReason // empty: not denied
		status     int
	}{
		{"npm ever hosted", registries.NPM, "@Acme/web", path, "", "@acme/web", DenyEverHosted, 403},
		{"npm unrelated", registries.NPM, "@acme/other", path, "", "@acme/web", "", 0},
		{"npm scope reserved", registries.NPM, "@acme/anything", path, "@acme", "", DenyReserved, 403},
		{"npm reserved wins the reason", registries.NPM, "@acme/web", path, "@acme", "@acme/web", DenyReserved, 403},
		{"pypi normalised ever hosted", registries.PyPI, "Friendly.Bard", path, "", "friendly_bard", DenyEverHosted, 403},
		{"pypi glob reservation", registries.PyPI, "acme-tools", path, "acme-*", "", DenyReserved, 403},
		{"nuget is a 404", registries.NuGet, "Contoso.Core", path, "", "contoso.core", DenyEverHosted, 404},
		{"nuget reserved is a 404", registries.NuGet, "Contoso.Core", path, "Contoso", "", DenyReserved, 404},
		{"maven ever hosted by artifact", registries.Maven, "com.acme:billing", path, "", "com.acme:billing", DenyEverHosted, 403},
		{"maven sibling artifact is served", registries.Maven, "com.acme:other", path, "", "com.acme:billing", "", 0},
		{"maven reservation covers by groupId", registries.Maven, "com.acme.x:any", path, "com.acme", "", DenyReserved, 403},
		{"maven bare groupId only meets reservations", registries.Maven, "com.acme", path, "", "com.acme:billing", "", 0},
		{"maven bare groupId reserved", registries.Maven, "com.acme.sub", path, "com.acme", "", DenyReserved, 403},
		{"go prefix", registries.Go, "github.com/acme/tool/v2", path, "github.com/acme", "", DenyReserved, 403},
		{"cargo ever hosted", registries.Cargo, "serde-json", path, "", "Serde_Json", DenyEverHosted, 403},
		{"composer vendor reserved", registries.Composer, "Acme/Billing", path, "acme", "", DenyReserved, 403},
		{"composer other vendor served", registries.Composer, "psr/log", path, "acme", "", "", 0},
		{"composer ever hosted", registries.Composer, "Acme/Billing", path, "", "acme/billing", DenyEverHosted, 403},
		{"composer sibling package served", registries.Composer, "acme/other", path, "", "acme/billing", "", 0},

		// Hostname-addressed ecosystems and classic Helm ignore the
		// ever-hosted record; reservations still deny.
		{"docker ever hosted ignored", registries.Docker, "acme/app", host, "", "acme/app", "", 0},
		{"docker reservation denies", registries.Docker, "acme/app", host, "acme", "", DenyReserved, 403},
		{"terraform ever hosted ignored", registries.Terraform, "acme/vpc/aws", host, "", "acme/vpc/aws", "", 0},
		{"terraform reservation denies", registries.Terraform, "acme/vpc/aws", host, "acme", "", DenyReserved, 403},
		{"helm oci ever hosted ignored", registries.Helm, "acme-web", host, "", "acme-web", "", 0},
		{"classic helm ever hosted ignored", registries.Helm, "acme-web", path, "", "acme-web", "", 0},
		{"classic helm reservation denies", registries.Helm, "acme-web", path, "acme", "", DenyReserved, 403},
		{"helm oci reservation denies", registries.Helm, "acme-web", host, "acme", "", DenyReserved, 403},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rs, eh := &memReservations{}, &memEverHosted{}
			if tc.reserved != "" {
				rs.add(tenant, tc.ecosystem, tc.reserved)
			}
			if tc.hosted != "" {
				if _, _, err := eh.RecordPublish(context.Background(), tenant, tc.ecosystem, tc.hosted, "g1"); err != nil {
					t.Fatalf("record: %v", err)
				}
			}
			d := NewDenier(rs, eh)
			den, err := d.MirrorDenied(context.Background(), tenant, tc.ecosystem, tc.pkg, tc.addressing)
			if err != nil {
				t.Fatalf("MirrorDenied: %v", err)
			}
			if den.Denied != (tc.want != "") || den.Reason != tc.want || den.Status != tc.status {
				t.Fatalf("got %+v, want reason %q status %d", den, tc.want, tc.status)
			}
		})
	}
}

// The go command downloads its toolchains from golang.org/toolchain through
// the proxy, so a reservation that covers it (golang.org) or a record that
// somehow holds it never denies it, while the rest of the prefix is denied.
func TestMirrorDenied_GoToolchainIsNeverDenied(t *testing.T) {
	rs, eh := &memReservations{}, &memEverHosted{}
	rs.add("t1", registries.Go, "golang.org/x")
	rs.add("t1", registries.Go, "golang.org/toolchain-tools")
	if _, _, err := eh.RecordPublish(context.Background(), "t1", registries.Go, "golang.org/toolchain", "g1"); err != nil {
		t.Fatal(err)
	}
	d := NewDenier(rs, eh)
	for name, want := range map[string]bool{
		"golang.org/toolchain":                 false,
		"golang.org/toolchain/x":               false,
		"golang.org/x/mod":                     true,
		"golang.org/toolchain-tools":           true,
		"golang.org/toolchain-tools/sub/pkg/z": true,
	} {
		den, err := d.MirrorDenied(context.Background(), "t1", registries.Go, name, registries.AddressingPath)
		if err != nil {
			t.Fatal(err)
		}
		if den.Denied != want {
			t.Errorf("MirrorDenied(%q) = %+v, want denied=%v", name, den, want)
		}
	}
	if !IsGoToolchain("golang.org/toolchain/x") || IsGoToolchain("golang.org/toolchainx") {
		t.Error("IsGoToolchain matches the wrong paths")
	}
}

func TestMirrorDenied_ReservationsAreOrganisationWideButRecordIsPerTenant(t *testing.T) {
	rs, eh := &memReservations{}, &memEverHosted{}
	// The store resolves the organisation; here t1 sees a reservation and
	// t2 (another organisation) sees none.
	rs.add("t1", registries.NPM, "@acme")
	eh.RecordPublish(context.Background(), "t1", registries.NPM, "left-pad", "g")
	d := NewDenier(rs, eh)
	ctx := context.Background()

	if den, _ := d.MirrorDenied(ctx, "t1", registries.NPM, "@acme/x", registries.AddressingPath); !den.Denied {
		t.Fatalf("t1 should be denied the reserved name")
	}
	if den, _ := d.MirrorDenied(ctx, "t2", registries.NPM, "@acme/x", registries.AddressingPath); den.Denied {
		t.Fatalf("another organisation's reservation denied t2")
	}
	if den, _ := d.MirrorDenied(ctx, "t2", registries.NPM, "left-pad", registries.AddressingPath); den.Denied {
		t.Fatalf("another tenant's ever-hosted name denied t2")
	}
}

func TestMirrorDenied_ErrorsAreReturnedAndNotCached(t *testing.T) {
	boom := errors.New("boom")
	d := NewDenier(&memReservations{err: boom}, &memEverHosted{})
	if _, err := d.MirrorDenied(context.Background(), "t1", registries.NPM, "x", registries.AddressingPath); !errors.Is(err, boom) {
		t.Fatalf("reservation store error: got %v", err)
	}
	d = NewDenier(&memReservations{}, &memEverHosted{err: boom})
	if _, err := d.MirrorDenied(context.Background(), "t1", registries.NPM, "x", registries.AddressingPath); !errors.Is(err, boom) {
		t.Fatalf("ever-hosted store error: got %v", err)
	}
	if d.Len() != 0 {
		t.Fatalf("a failed lookup was cached")
	}
	// Reservations-only lookups do not touch the ever-hosted store.
	if _, err := d.MirrorDenied(context.Background(), "t1", registries.Docker, "x", registries.AddressingHostname); err != nil {
		t.Fatalf("hostname-addressed lookup consulted the ever-hosted store: %v", err)
	}
}

type fakeClock struct{ t time.Time }

func (f *fakeClock) now() time.Time { return f.t }

func TestDenierCacheTTLAndInvalidation(t *testing.T) {
	clock := &fakeClock{t: time.Unix(1_000_000, 0)}
	rs, eh := &memReservations{}, &memEverHosted{}
	d := NewDenier(rs, eh, WithDenyTTL(10*time.Second), withDenyClock(clock.now))
	ctx := context.Background()
	check := func(tenant, pkg string) Denial {
		t.Helper()
		den, err := d.MirrorDenied(ctx, tenant, registries.NPM, pkg, registries.AddressingPath)
		if err != nil {
			t.Fatalf("MirrorDenied: %v", err)
		}
		return den
	}

	if check("t1", "left-pad").Denied {
		t.Fatalf("denied before anything was hosted")
	}
	if check("t1", "left-pad"); rs.calls != 1 || eh.calls != 1 {
		t.Fatalf("second lookup was not served from the cache: %d reservation reads, %d record reads", rs.calls, eh.calls)
	}

	// A change made through another instance is seen after the TTL...
	eh.RecordPublish(ctx, "t1", registries.NPM, "left-pad", "g")
	if check("t1", "left-pad").Denied {
		t.Fatalf("stale entry expired early")
	}
	clock.t = clock.t.Add(11 * time.Second)
	if !check("t1", "left-pad").Denied {
		t.Fatalf("the cached decision outlived its TTL")
	}

	// ...a change made through this one at once.
	if check("t1", "@new/x").Denied {
		t.Fatalf("setup: @new/x denied before it was reserved")
	}
	rs.add("t1", registries.NPM, "@new")
	if check("t1", "@new/x").Denied {
		t.Fatalf("the cached allow was not served")
	}
	d.Invalidate("", registries.NPM)
	if d.Len() != 0 {
		t.Fatalf("Invalidate left %d entries", d.Len())
	}
	if !check("t1", "@new/x").Denied {
		t.Fatalf("after Invalidate the new reservation is not seen")
	}
}

func TestDenierInvalidateScopes(t *testing.T) {
	d := NewDenier(&memReservations{}, &memEverHosted{})
	ctx := context.Background()
	for _, k := range []struct {
		tenant string
		eco    ecosystem.Ecosystem
	}{{"t1", registries.NPM}, {"t2", registries.NPM}, {"t1", registries.PyPI}} {
		if _, err := d.MirrorDenied(ctx, k.tenant, k.eco, "x", registries.AddressingPath); err != nil {
			t.Fatal(err)
		}
	}
	d.Invalidate("t1", registries.NPM)
	if d.Len() != 2 {
		t.Fatalf("tenant-scoped Invalidate left %d entries, want 2", d.Len())
	}
	d.Invalidate("", registries.NPM)
	if d.Len() != 1 {
		t.Fatalf("ecosystem-wide Invalidate left %d entries, want 1 (the PyPI one)", d.Len())
	}
	var nilDenier *Denier
	nilDenier.Invalidate("t1", registries.NPM) // must not panic
}

func TestDenierRecordPublishInvalidatesCachedAllow(t *testing.T) {
	rs, eh := &memReservations{}, &memEverHosted{}
	d := NewDenier(rs, eh)
	ctx := context.Background()

	if den, _ := d.MirrorDenied(ctx, "t1", registries.PyPI, "requests", registries.AddressingPath); den.Denied {
		t.Fatalf("denied before publish")
	}
	rec, err := d.RecordPublish(ctx, "t1", registries.PyPI, "requests", "g1")
	if err != nil || rec.Name != "requests" || rec.FirstRegistryID != "g1" {
		t.Fatalf("RecordPublish: %+v, %v", rec, err)
	}
	if den, _ := d.MirrorDenied(ctx, "t1", registries.PyPI, "requests", registries.AddressingPath); !den.Denied || den.Reason != DenyEverHosted {
		t.Fatalf("a recorded publish was not denied at once: %+v", den)
	}
	// Idempotent, and releasing is visible after an Invalidate.
	if _, err := d.RecordPublish(ctx, "t1", registries.PyPI, "requests", "g2"); err != nil {
		t.Fatalf("second RecordPublish: %v", err)
	}
	eh.remove("t1", registries.PyPI, "requests")
	d.Invalidate("t1", registries.PyPI)
	if den, _ := d.MirrorDenied(ctx, "t1", registries.PyPI, "requests", registries.AddressingPath); den.Denied {
		t.Fatalf("a released name is still denied")
	}
	if _, err := d.RecordPublish(ctx, "t1", registries.Maven, "no-artifact", "g"); !errors.Is(err, ErrInvalidName) {
		t.Fatalf("invalid name: %v", err)
	}
}

func TestDenierCacheIsBounded(t *testing.T) {
	d := NewDenier(&memReservations{}, &memEverHosted{}, WithDenyMaxEntries(8))
	ctx := context.Background()
	for i := range 100 {
		name := "pkg-" + string(rune('a'+i%26)) + string(rune('a'+i/26))
		if _, err := d.MirrorDenied(ctx, "t1", registries.NPM, name, registries.AddressingPath); err != nil {
			t.Fatal(err)
		}
		if d.Len() > 8 {
			t.Fatalf("cache holds %d entries, bound is 8", d.Len())
		}
	}
}

func TestDenierCacheDisabled(t *testing.T) {
	rs, eh := &memReservations{}, &memEverHosted{}
	d := NewDenier(rs, eh, WithDenyTTL(0))
	for range 3 {
		if _, err := d.MirrorDenied(context.Background(), "t1", registries.NPM, "x", registries.AddressingPath); err != nil {
			t.Fatal(err)
		}
	}
	if rs.calls != 3 || d.Len() != 0 {
		t.Fatalf("caching was not disabled: %d reads, %d entries", rs.calls, d.Len())
	}
}

func TestMirrorDenyFilter(t *testing.T) {
	ctx := context.Background()
	rs, eh := &memReservations{}, &memEverHosted{}
	d := NewDenier(rs, eh)

	deny, err := d.MirrorDenyFilter(ctx, "t1", registries.RubyGems, registries.AddressingPath)
	if err != nil || deny != nil {
		t.Fatalf("with nothing reserved or hosted: filter = %v, err = %v, want nil", deny != nil, err)
	}

	rs.add("t1", registries.RubyGems, "acme-*")
	rs.add("t2", registries.RubyGems, "other-*")
	if _, _, err := eh.RecordPublish(ctx, "t1", registries.RubyGems, "Hosted-Gem", "r1"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := eh.RecordPublish(ctx, "t2", registries.RubyGems, "elsewhere", "r2"); err != nil {
		t.Fatal(err)
	}
	deny, err = d.MirrorDenyFilter(ctx, "t1", registries.RubyGems, registries.AddressingPath)
	if err != nil || deny == nil {
		t.Fatalf("filter = %v, err = %v", deny != nil, err)
	}
	for name, want := range map[string]bool{
		"acme-tools": true, "ACME-Tools": true, "hosted-gem": true, "Hosted-Gem": true,
		"rails": false, "other-x": false, "elsewhere": false,
	} {
		if got := deny(name); got != want {
			t.Errorf("deny(%q) = %v, want %v", name, got, want)
		}
	}

	// Each decision agrees with MirrorDenied.
	for _, name := range []string{"acme-tools", "hosted-gem", "rails"} {
		den, err := d.MirrorDenied(ctx, "t1", registries.RubyGems, name, registries.AddressingPath)
		if err != nil || den.Denied != deny(name) {
			t.Errorf("%q: MirrorDenied = %v, %v; filter = %v", name, den.Denied, err, deny(name))
		}
	}

	eh.err = errors.New("db down")
	if _, err := d.MirrorDenyFilter(ctx, "t1", registries.RubyGems, registries.AddressingPath); err == nil {
		t.Fatal("a failed read must be an error")
	}
}

func TestNameKey(t *testing.T) {
	for _, tc := range []struct {
		eco      ecosystem.Ecosystem
		in, want string
		ok       bool
	}{
		{registries.PyPI, "Friendly_Bard", "friendly-bard", true},
		{registries.Maven, "Com.Acme:Billing", "com.acme:billing", true},
		{registries.Maven, "com.acme", "", false},
		{registries.Maven, "a:b:c", "", false},
		{registries.NPM, "@Acme/Web", "@acme/web", true},
		{registries.NPM, "  ", "", false},
		{"nope", "x", "", false},
	} {
		got, err := NameKey(tc.eco, tc.in)
		if (err == nil) != tc.ok || got != tc.want {
			t.Errorf("NameKey(%s, %q) = %q, %v; want %q ok=%v", tc.eco, tc.in, got, err, tc.want, tc.ok)
		}
		if err != nil && !errors.Is(err, ErrInvalidName) {
			t.Errorf("NameKey error %v does not wrap ErrInvalidName", err)
		}
	}
}
