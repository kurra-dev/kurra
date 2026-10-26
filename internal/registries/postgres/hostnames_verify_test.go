package postgres_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
)

// verifyingStore is the store of a deployment that verifies names before it
// claims them.
func verifyingStore(e env) *registriespg.Store {
	return registriespg.New(e.db, registries.BaseDomain(baseDomain), registriespg.WithVerifiedHostnames())
}

func verifiedHost(t *testing.T, e env, tenantID, registryID, host string) registries.RegistryHostname {
	t.Helper()
	hs, err := e.store.ListHostnames(context.Background(), tenantID, registryID)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range hs {
		if h.Hostname == host {
			return h
		}
	}
	t.Fatalf("%s is not a host of %s: %+v", host, registryID, hs)
	return registries.RegistryHostname{}
}

func TestVerifyingStoreStampsOnlyNamesOutsideTheBaseDomain(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	vs := verifyingStore(e)
	tenantID := e.tenant(t)

	in := hostMirror(tenantID, ecosystem.Docker, uniq("img"))
	in.CustomHostname = customHost("docker")
	r, err := vs.Create(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if h := verifiedHost(t, e, tenantID, r.ID, r.Hostname); h.VerifiedAt == nil {
		t.Errorf("a custom name outside the base domain was not stamped: %+v", h)
	}
	if h := verifiedHost(t, e, tenantID, r.ID, mustPlatform(t, e, tenantID, r.ID)); h.VerifiedAt != nil {
		t.Errorf("the platform name was stamped: %+v", h)
	}

	label := uniq("lbl") + "." + baseDomain
	if _, err := vs.SetPrimaryHostname(ctx, tenantID, r.ID, label, 0); err != nil {
		t.Fatal(err)
	}
	if h := verifiedHost(t, e, tenantID, r.ID, label); h.VerifiedAt != nil {
		t.Errorf("a name under the base domain was stamped: %+v", h)
	}
	later := customHost("images")
	if _, err := vs.SetPrimaryHostname(ctx, tenantID, r.ID, later, 0); err != nil {
		t.Fatal(err)
	}
	if h := verifiedHost(t, e, tenantID, r.ID, later); h.VerifiedAt == nil {
		t.Errorf("a name claimed later was not stamped: %+v", h)
	}

	// Without the option nothing is stamped, so the job never touches it.
	plain := hostMirror(tenantID, ecosystem.Docker, uniq("img"))
	plain.CustomHostname = customHost("plain")
	p, err := e.store.Create(ctx, plain)
	if err != nil {
		t.Fatal(err)
	}
	if h := verifiedHost(t, e, tenantID, p.ID, p.Hostname); h.VerifiedAt != nil {
		t.Errorf("a store that does not verify stamped a name: %+v", h)
	}
}

func mustPlatform(t *testing.T, e env, tenantID, registryID string) string {
	t.Helper()
	hs, err := e.store.ListHostnames(context.Background(), tenantID, registryID)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range hs {
		if h.Kind == registries.HostnamePlatform {
			return h.Hostname
		}
	}
	t.Fatal("no platform host")
	return ""
}

func TestListVerifiedHostnames(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	vs := verifyingStore(e)
	tenantID := e.tenant(t)

	in := hostMirror(tenantID, ecosystem.Docker, uniq("img"))
	in.CustomHostname = customHost("docker")
	r, err := vs.Create(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	plain := hostMirror(tenantID, ecosystem.Docker, uniq("img"))
	plain.CustomHostname = customHost("plain")
	if _, err := e.store.Create(ctx, plain); err != nil {
		t.Fatal(err)
	}

	all, err := vs.ListVerifiedHostnames(ctx, 100000)
	if err != nil {
		t.Fatal(err)
	}
	var got *registries.VerifiedHostname
	for i := range all {
		if all[i].RegistryID == r.ID {
			got = &all[i]
		}
		if all[i].Hostname == plain.CustomHostname {
			t.Errorf("an unverified name is listed: %+v", all[i])
		}
	}
	if got == nil || got.Hostname != r.Hostname || got.TenantID != tenantID ||
		got.Platform != mustPlatform(t, e, tenantID, r.ID) || got.FailingSince != nil {
		t.Fatalf("listed = %+v", got)
	}
	if limited, err := vs.ListVerifiedHostnames(ctx, 1); err != nil || len(limited) != 1 {
		t.Errorf("limit 1: %d, %v", len(limited), err)
	}
}

func TestRecordHostnameCheck(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	vs := verifyingStore(e)
	tenantID := e.tenant(t)
	const grace = 24 * time.Hour
	start := time.Now().UTC().Truncate(time.Second)

	in := hostMirror(tenantID, ecosystem.Docker, uniq("img"))
	in.CustomHostname = customHost("docker")
	r, err := vs.Create(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	host, platform := r.Hostname, mustPlatform(t, e, tenantID, r.ID)
	record := func(passed bool, at time.Time) registries.HostnameCheckResult {
		t.Helper()
		res, err := vs.RecordHostnameCheck(ctx, host, passed, at, grace)
		if err != nil {
			t.Fatalf("RecordHostnameCheck: %v", err)
		}
		return res
	}

	// A pass stamps the time.
	res := record(true, start)
	if res.Outcome != registries.HostnameCheckPassed || res.Registry.ID != r.ID {
		t.Fatalf("pass = %+v", res)
	}
	if h := verifiedHost(t, e, tenantID, r.ID, host); h.VerifiedAt == nil || !h.VerifiedAt.Equal(start) || h.VerifyFailingSince != nil {
		t.Errorf("after a pass: %+v", h)
	}

	// The first failure starts the clock; the next does not move it.
	res = record(false, start.Add(time.Hour))
	if res.Outcome != registries.HostnameCheckFailing || !res.NewlyFailing {
		t.Fatalf("first failure = %+v", res)
	}
	res = record(false, start.Add(2*time.Hour))
	if res.Outcome != registries.HostnameCheckFailing || res.NewlyFailing {
		t.Fatalf("second failure = %+v", res)
	}
	h := verifiedHost(t, e, tenantID, r.ID, host)
	if h.VerifyFailingSince == nil || !h.VerifyFailingSince.Equal(start.Add(time.Hour)) {
		t.Errorf("failing since = %v, want the first failure", h.VerifyFailingSince)
	}
	if listed, _ := vs.ListVerifiedHostnames(ctx, 100000); !hasFailing(listed, host) {
		t.Errorf("the list does not show the failure")
	}

	// A pass in time clears it.
	record(true, start.Add(3*time.Hour))
	if h := verifiedHost(t, e, tenantID, r.ID, host); h.VerifyFailingSince != nil {
		t.Errorf("a pass did not clear the failure: %+v", h)
	}

	// Failing for the whole grace period releases the name; the primary falls
	// back to the platform host, which keeps serving.
	record(false, start.Add(4*time.Hour))
	res = record(false, start.Add(4*time.Hour+grace))
	if res.Outcome != registries.HostnameCheckReleased || !res.Primary || res.Registry.Hostname != platform {
		t.Fatalf("after the grace period = %+v", res)
	}
	if _, err := e.store.FindByHostname(ctx, host); !errors.Is(err, registries.ErrNotFound) {
		t.Errorf("a released name still serves: %v", err)
	}
	got, err := e.store.Get(ctx, tenantID, r.ID)
	if err != nil || got.Hostname != platform {
		t.Errorf("registry hostname = %q, %v; want the platform host %q", got.Hostname, err, platform)
	}
	if found, err := e.store.FindByHostname(ctx, platform); err != nil || found.ID != r.ID {
		t.Errorf("the platform host stopped serving: %+v, %v", found, err)
	}
	if res = record(false, start.Add(5*time.Hour+grace)); res.Outcome != registries.HostnameCheckGone {
		t.Errorf("a released name checked again = %+v", res)
	}

	// Free for anyone to claim after the lapse, as after a release.
	other := hostMirror(e.tenant(t), ecosystem.Docker, uniq("img"))
	other.CustomHostname = host
	if _, err := vs.Create(ctx, other); err != nil {
		t.Errorf("claim of a lapsed name: %v", err)
	}
}

func hasFailing(list []registries.VerifiedHostname, host string) bool {
	for _, v := range list {
		if v.Hostname == host && v.FailingSince != nil {
			return true
		}
	}
	return false
}

func TestRecordHostnameCheckReleasesANonPrimaryAndIgnoresUnverified(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	vs := verifyingStore(e)
	tenantID := e.tenant(t)
	now := time.Now().UTC()

	in := hostMirror(tenantID, ecosystem.Docker, uniq("img"))
	in.CustomHostname = customHost("old")
	r, err := vs.Create(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	old := r.Hostname
	if _, err := vs.SetPrimaryHostname(ctx, tenantID, r.ID, customHost("new"), 0); err != nil {
		t.Fatal(err)
	}

	// Grace zero releases on the first failure.
	res, err := vs.RecordHostnameCheck(ctx, old, false, now, 0)
	if err != nil || res.Outcome != registries.HostnameCheckReleased || res.Primary {
		t.Fatalf("release of a non-primary = %+v, %v", res, err)
	}
	got, err := e.store.Get(ctx, tenantID, r.ID)
	if err != nil || got.Hostname == old {
		t.Errorf("the primary changed: %+v, %v", got, err)
	}

	// A name nothing verified is not the job's to touch.
	plain := hostMirror(tenantID, ecosystem.Docker, uniq("img"))
	plain.CustomHostname = customHost("plain")
	if _, err := e.store.Create(ctx, plain); err != nil {
		t.Fatal(err)
	}
	if res, err = vs.RecordHostnameCheck(ctx, plain.CustomHostname, false, now, 0); err != nil || res.Outcome != registries.HostnameCheckGone {
		t.Errorf("unverified name = %+v, %v", res, err)
	}
	if _, err := e.store.FindByHostname(ctx, plain.CustomHostname); err != nil {
		t.Errorf("an unverified name was released: %v", err)
	}
}
