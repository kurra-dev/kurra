package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
	"github.com/kurra-dev/kurra/internal/reservations/reservationstest"
)

func tfDenyEnv(t *testing.T, denied ...string) *tfMirrorEnv {
	t.Helper()
	env := newTFMirrorEnv(t)
	env.denier.setDenied(denied...)
	return env
}

// A denied name is a 403 in the registry error shape on every route that names
// it, without any request to the upstream; the message names neither a tenant
// nor a registry.
func TestTerraformMirrorDeny_RefusesEveryRoute(t *testing.T) {
	env := tfDenyEnv(t, "acme/widget", "acme/vpc/aws")
	for _, path := range []string{
		"/terraform/providers/v1/acme/widget/versions",
		"/terraform/providers/v1/acme/widget/1.0.0/download/linux/amd64",
		"/terraform/modules/v1/acme/vpc/aws/versions",
		"/terraform/modules/v1/acme/vpc/aws/1.0.0/download",
	} {
		rec := env.get(tfHostA, path)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("GET %s: status = %d, want 403 (body: %s)", path, rec.Code, rec.Body.String())
		}
		body := rec.Body.String()
		if !strings.Contains(body, `"errors"`) || !strings.Contains(body, "reserved by a hosted registry") {
			t.Fatalf("GET %s: body %q is not an error saying the name is reserved", path, body)
		}
		if strings.Contains(body, tfHostTenant) || strings.Contains(body, "mirror-a") {
			t.Fatalf("GET %s: body %q names a tenant or registry", path, body)
		}
	}
	if env.a.totalHits() != 0 {
		t.Fatalf("a denied name reached the upstream %d times", env.a.totalHits())
	}
	if len(env.denier.calls) == 0 {
		t.Fatal("no deny lookup was made")
	}
	for _, c := range env.denier.calls {
		if c.tenantID != tfHostTenant || c.ecosystem != string(ecosystem.Terraform) || c.addressing != registries.AddressingHostname {
			t.Fatalf("deny lookup = %+v, want the tenant's, for terraform, hostname addressed", c)
		}
	}
}

// Download URLs issued before a name was reserved stop working, also when the
// file is cached, and work again once the reservation is lifted. The name asked
// about is the one the token binds, so a denied name cannot be fetched through
// another name's path.
func TestTerraformMirrorDeny_BlocksCachedFiles(t *testing.T) {
	env := tfDenyEnv(t)
	zip, shasums, _ := env.providerLocations(t, tfHostA)
	module := env.moduleLocation(t, tfHostA)
	for _, path := range []string{zip, shasums, module} {
		if rec := env.archive(tfHostA, path); rec.Code != http.StatusOK {
			t.Fatalf("GET %s before the reservation: status = %d", path, rec.Code)
		}
	}
	env.a.api.Close()
	env.a.cdn.Close()

	env.denier.setDenied("acme/widget", "acme/vpc/aws")
	for _, path := range []string{zip, shasums, module} {
		if rec := env.archive(tfHostA, path); rec.Code != http.StatusForbidden {
			t.Fatalf("GET %s while reserved: status = %d, want 403 although it is cached", path, rec.Code)
		}
	}
	env.denier.setDenied()
	for _, path := range []string{zip, shasums, module} {
		if rec := env.archive(tfHostA, path); rec.Code != http.StatusOK {
			t.Fatalf("GET %s after release: status = %d, want 200 from the cache", path, rec.Code)
		}
	}
}

// With the upstream down, a name that is not denied is still served stale
// while a denied one is refused.
func TestTerraformMirrorDeny_StaleMetadataStillServedForOtherNames(t *testing.T) {
	env := tfDenyEnv(t, "acme/widget")
	for _, path := range []string{"/terraform/providers/v1/other/thing/versions", "/terraform/modules/v1/other/mod/aws/versions"} {
		if rec := env.get(tfHostA, path); rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status = %d", path, rec.Code)
		}
	}
	env.a.api.Close()

	for _, path := range []string{"/terraform/providers/v1/other/thing/versions", "/terraform/modules/v1/other/mod/aws/versions"} {
		if rec := env.get(tfHostA, path); rec.Code != http.StatusOK || rec.Header().Get("X-Kurra-Stale") != "true" {
			t.Fatalf("GET %s: status = %d, want a stale 200", path, rec.Code)
		}
	}
	if rec := env.get(tfHostA, "/terraform/providers/v1/acme/widget/versions"); rec.Code != http.StatusForbidden {
		t.Fatalf("acme/widget: status = %d, want 403", rec.Code)
	}
}

// A reserved name is refused however the address is cased, since the lookup
// is made with the name as Terraform normalises it.
func TestTerraformMirrorDeny_AsksAboutTheLowercasedName(t *testing.T) {
	env := tfDenyEnv(t)
	env.get(tfHostA, "/terraform/providers/v1/ACME/Widget/versions")
	env.get(tfHostA, "/terraform/modules/v1/ACME/VPC/AWS/versions")
	var names []string
	for _, c := range env.denier.calls {
		names = append(names, c.name)
	}
	if strings.Join(names, ",") != "acme/widget,acme/vpc/aws" {
		t.Fatalf("deny lookups = %v", names)
	}
}

// A failed lookup refuses (502) instead of serving a name that might be
// hosted here, and nothing reaches the upstream.
func TestTerraformMirrorDeny_LookupFailureIs502(t *testing.T) {
	env := tfDenyEnv(t)
	zip, _, _ := env.providerLocations(t, tfHostA)
	before := env.a.totalHits()
	env.denier.err = errors.New("db down")
	for _, path := range []string{
		"/terraform/providers/v1/acme/widget/versions",
		"/terraform/modules/v1/acme/vpc/aws/1.0.0/download",
	} {
		if rec := env.get(tfHostA, path); rec.Code != http.StatusBadGateway {
			t.Fatalf("GET %s: status = %d, want 502", path, rec.Code)
		}
	}
	if rec := env.archive(tfHostA, zip); rec.Code != http.StatusBadGateway {
		t.Fatalf("zip: status = %d, want 502", rec.Code)
	}
	if env.a.totalHits() != before {
		t.Fatalf("%d requests reached the upstream after a failed lookup", env.a.totalHits()-before)
	}
}

// With the real deny list: a namespace a hosted registry of the tenant
// reserves is refused on the mirror (its providers and its modules), but a name
// the tenant has merely published to a hosted registry is not: Terraform
// addresses carry the registry's own host, so a hosted name never shadows the
// mirror's.
func TestTerraformMirrorDeny_ReservationsDenyButEverHostedDoesNot(t *testing.T) {
	env := newTFMirrorEnv(t)
	ctx := context.Background()
	hosted, err := env.store.Create(ctx, registries.Registry{TenantID: tfHostTenant, Ecosystem: ecosystem.Terraform, Kind: registries.KindHosted, Slug: "internal", DisplayName: "internal"})
	if err != nil {
		t.Fatal(err)
	}
	rs := &reservationstest.Reservations{Regs: env.store}
	if _, err := rs.Add(ctx, tfHostTenant, hosted.ID, "acme", "tester"); err != nil {
		t.Fatal(err)
	}
	eh := &reservationstest.EverHosted{}
	if _, _, err := eh.RecordPublish(ctx, tfHostTenant, ecosystem.Terraform, "other/thing", hosted.ID); err != nil {
		t.Fatal(err)
	}
	env.deps.MirrorDenier = reservations.NewDenier(rs, eh, reservations.WithDenyTTL(0))
	env.rebuild()

	for _, path := range []string{
		"/terraform/providers/v1/acme/widget/versions",
		"/terraform/modules/v1/acme/vpc/aws/versions",
		"/terraform/modules/v1/Acme/vpc/aws/1.0.0/download",
	} {
		if rec := env.get(tfHostA, path); rec.Code != http.StatusForbidden {
			t.Errorf("GET %s: status = %d, want 403", path, rec.Code)
		}
	}
	if env.a.totalHits() != 0 {
		t.Fatalf("denied names reached the upstream %d times", env.a.totalHits())
	}
	for _, path := range []string{"/terraform/providers/v1/other/thing/versions", "/terraform/modules/v1/other/mod/aws/versions"} {
		if rec := env.get(tfHostA, path); rec.Code != http.StatusOK {
			t.Errorf("GET %s: status = %d, want 200: an ever-hosted name is not a reason to refuse on a hostname-addressed mirror", path, rec.Code)
		}
	}
}

// Discovery names no package, so a reservation does not touch it.
func TestTerraformMirrorDeny_DiscoveryIsNotDenied(t *testing.T) {
	env := tfDenyEnv(t, "acme/widget")
	if rec := env.get(tfHostA, "/.well-known/terraform.json"); rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
}
