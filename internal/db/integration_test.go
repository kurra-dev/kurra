package db_test

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/therealgambo/cachegate/internal/auth"
	authpg "github.com/therealgambo/cachegate/internal/auth/postgres"
	"github.com/therealgambo/cachegate/internal/bucket"
	bucketpg "github.com/therealgambo/cachegate/internal/bucket/postgres"
	"github.com/therealgambo/cachegate/internal/credential"
	credentialpg "github.com/therealgambo/cachegate/internal/credential/postgres"
	"github.com/therealgambo/cachegate/internal/db"
	"github.com/therealgambo/cachegate/internal/helmchart"
	helmchartpg "github.com/therealgambo/cachegate/internal/helmchart/postgres"
	"github.com/therealgambo/cachegate/internal/helmregistry"
	helmregistrypg "github.com/therealgambo/cachegate/internal/helmregistry/postgres"
	"github.com/therealgambo/cachegate/internal/manifesttag"
	manifesttagpg "github.com/therealgambo/cachegate/internal/manifesttag/postgres"
	orgpg "github.com/therealgambo/cachegate/internal/org/postgres"
	"github.com/therealgambo/cachegate/internal/tenancy"
	tenancypg "github.com/therealgambo/cachegate/internal/tenancy/postgres"
	"github.com/therealgambo/cachegate/internal/upstream"
	upstreampg "github.com/therealgambo/cachegate/internal/upstream/postgres"
	usagepg "github.com/therealgambo/cachegate/internal/usage/postgres"
)

// TestPlatformIntegration exercises the migrated schema plus the
// tenancy/auth/usage stores together against a real PostgreSQL database.
// Skipped unless CACHEGATE_TEST_DATABASE_URL is set — see
// deploy/docker-compose.dev.yml for a local instance to point it at.
func TestPlatformIntegration(t *testing.T) {
	dsn := os.Getenv("CACHEGATE_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("CACHEGATE_TEST_DATABASE_URL not set")
	}

	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer database.Close()

	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	orgStore := orgpg.New(database)
	tenancyStore := tenancypg.New(database)
	tokenStore := authpg.New(database)
	usageStore := usagepg.New(database)
	upstreamStore := upstreampg.New(database)
	credentialStore := credentialpg.New(database)
	bucketStore := bucketpg.New(database)
	helmRegistryStore := helmregistrypg.New(database)
	manifestTagStore := manifesttagpg.New(database)
	helmChartStore := helmchartpg.New(database)

	organization, err := orgStore.CreateOrganization(ctx, "Acme", uniqueSlug())
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	tenant, err := tenancyStore.CreateTenant(ctx, organization.ID, "Acme", uniqueSlug())
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	project, err := tenancyStore.CreateProject(ctx, tenant.ID, "Default", "default")
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	user, err := tenancyStore.CreateUser(ctx, tenant.ID, "owner@example.com")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if _, err := tenancyStore.AddMembership(ctx, user.ID, tenant.ID, tenancy.RoleAdmin); err != nil {
		t.Fatalf("AddMembership: %v", err)
	}
	if m, err := tenancyStore.GetMembership(ctx, user.ID, tenant.ID); err != nil || m.Role != tenancy.RoleAdmin {
		t.Fatalf("GetMembership: %v, %+v", err, m)
	}

	token, err := tokenStore.CreateToken(ctx, tenant.ID, project.ID, "ci", tenancy.RoleAdmin, user.ID)
	if err != nil {
		t.Fatalf("CreateToken: %v", err)
	}
	if token.Plaintext == "" {
		t.Fatal("expected a plaintext token")
	}

	principal, err := tokenStore.VerifyToken(ctx, token.Plaintext)
	if err != nil {
		t.Fatalf("VerifyToken: %v", err)
	}
	if principal.TenantID != tenant.ID || principal.ProjectID != project.ID || principal.Role != tenancy.RoleAdmin {
		t.Fatalf("unexpected principal: %+v", principal)
	}
	if principal.OrganizationID != organization.ID {
		t.Fatalf("expected VerifyToken to resolve OrganizationID via the tenants join, got %q, want %q", principal.OrganizationID, organization.ID)
	}

	if err := tokenStore.RevokeToken(ctx, tenant.ID, token.ID); err != nil {
		t.Fatalf("RevokeToken: %v", err)
	}
	if _, err := tokenStore.VerifyToken(ctx, token.Plaintext); !errors.Is(err, auth.ErrInvalidToken) {
		t.Fatalf("expected ErrInvalidToken after revoke, got %v", err)
	}

	if err := usageStore.RecordRequest(ctx, tenant.ID, project.ID, "npm", 1024, false); err != nil {
		t.Fatalf("RecordRequest (miss): %v", err)
	}
	if err := usageStore.RecordRequest(ctx, tenant.ID, project.ID, "npm", 512, true); err != nil {
		t.Fatalf("RecordRequest (hit): %v", err)
	}

	counters, err := usageStore.TenantUsage(ctx, tenant.ID)
	if err != nil {
		t.Fatalf("TenantUsage: %v", err)
	}
	if len(counters) != 1 {
		t.Fatalf("expected 1 ecosystem's counters, got %d: %+v", len(counters), counters)
	}
	c := counters[0]
	if c.Ecosystem != "npm" || c.RequestCount != 2 || c.CacheHitCount != 1 || c.BytesServed != 1536 {
		t.Fatalf("unexpected counters: %+v", c)
	}

	// Organization settings override the tenant's own on conflict.
	if err := tenancyStore.SetTenantSettings(ctx, tenant.ID, map[string]any{"max_blob_mb": float64(500)}); err != nil {
		t.Fatalf("SetTenantSettings: %v", err)
	}
	if err := orgStore.SetSettings(ctx, organization.ID, map[string]any{"max_blob_mb": float64(100)}); err != nil {
		t.Fatalf("SetSettings: %v", err)
	}
	effective, err := tenancy.EffectiveSettings(ctx, tenancyStore, orgStore, tenant.ID)
	if err != nil {
		t.Fatalf("EffectiveSettings: %v", err)
	}
	if effective["max_blob_mb"] != float64(100) {
		t.Fatalf("expected the organization's setting to win, got %+v", effective)
	}

	// A tenant-configured OCI upstream round-trips through the store.
	up, err := upstreamStore.CreateUpstream(ctx, tenant.ID, "docker-hub", "acme-docker."+uniqueSlug()+".test", "registry-1.docker.io", "docker")
	if err != nil {
		t.Fatalf("CreateUpstream: %v", err)
	}
	got, err := upstreamStore.GetUpstreamByHostname(ctx, up.Hostname)
	if err != nil || got.ID != up.ID {
		t.Fatalf("GetUpstreamByHostname: %v, %+v", err, got)
	}
	if err := upstreamStore.DeleteUpstream(ctx, tenant.ID, up.ID); err != nil {
		t.Fatalf("DeleteUpstream: %v", err)
	}

	// A tenant-configured upstream credential round-trips through the
	// store, including the secret it was created with — GetCredential is
	// the one place that's ever returned, never over the admin API.
	if _, err := credentialStore.SetCredential(ctx, tenant.ID, "npm", "", "bearer", "", "npm-secret-token"); err != nil {
		t.Fatalf("SetCredential: %v", err)
	}
	resolved, err := credentialStore.GetCredential(ctx, tenant.ID, "npm", "")
	if err != nil {
		t.Fatalf("GetCredential: %v", err)
	}
	if resolved.Secret != "npm-secret-token" || resolved.Scheme != "bearer" {
		t.Fatalf("unexpected resolved credential: %+v", resolved)
	}

	// Re-setting the same (tenant, ecosystem) upserts rather than
	// conflicting.
	if _, err := credentialStore.SetCredential(ctx, tenant.ID, "npm", "", "bearer", "", "rotated-token"); err != nil {
		t.Fatalf("SetCredential (rotate): %v", err)
	}
	resolved, err = credentialStore.GetCredential(ctx, tenant.ID, "npm", "")
	if err != nil {
		t.Fatalf("GetCredential (after rotate): %v", err)
	}
	if resolved.Secret != "rotated-token" {
		t.Fatalf("expected rotated secret, got %q", resolved.Secret)
	}

	creds, err := credentialStore.ListCredentials(ctx, tenant.ID)
	if err != nil {
		t.Fatalf("ListCredentials: %v", err)
	}
	if len(creds) != 1 || creds[0].Ecosystem != "npm" {
		t.Fatalf("unexpected credential list: %+v", creds)
	}

	if err := credentialStore.DeleteCredential(ctx, tenant.ID, creds[0].ID); err != nil {
		t.Fatalf("DeleteCredential: %v", err)
	}
	if _, err := credentialStore.GetCredential(ctx, tenant.ID, "npm", ""); !errors.Is(err, credential.ErrNotFound) {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}

	// A tenant's bucket round-trips through the store, and external_id
	// survives an update — see bucket.Store.SetBucket's doc on why it's
	// deliberately excluded from the upsert's Set(...) chain.
	if _, err := bucketStore.GetBucket(ctx, tenant.ID); !errors.Is(err, bucket.ErrNotFound) {
		t.Fatalf("expected ErrNotFound before any bucket is configured, got %v", err)
	}
	b1, err := bucketStore.SetBucket(ctx, tenant.ID, "acme-cache", "us-east-1", "arn:aws:iam::123456789012:role/acme-cachegate")
	if err != nil {
		t.Fatalf("SetBucket: %v", err)
	}
	if b1.ExternalID == "" {
		t.Fatal("expected SetBucket to generate an external_id")
	}
	b2, err := bucketStore.SetBucket(ctx, tenant.ID, "acme-cache-renamed", "us-west-2", "arn:aws:iam::123456789012:role/acme-cachegate")
	if err != nil {
		t.Fatalf("SetBucket (update): %v", err)
	}
	if b2.ExternalID != b1.ExternalID {
		t.Fatalf("expected external_id to survive an update, got %q, want %q", b2.ExternalID, b1.ExternalID)
	}
	if b2.Bucket != "acme-cache-renamed" || b2.Region != "us-west-2" {
		t.Fatalf("expected bucket/region to update, got %+v", b2)
	}
	got2, err := bucketStore.GetBucket(ctx, tenant.ID)
	if err != nil || got2 != b2 {
		t.Fatalf("GetBucket: %v, %+v", err, got2)
	}
	if err := bucketStore.DeleteBucket(ctx, tenant.ID); err != nil {
		t.Fatalf("DeleteBucket: %v", err)
	}
	if _, err := bucketStore.GetBucket(ctx, tenant.ID); !errors.Is(err, bucket.ErrNotFound) {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}

	// A tenant-hosted virtual Helm registry round-trips through the
	// store, and its hostname claim is enforced atomically across tenants
	// — this is the one test that actually exercises
	// registry_hostname_claims, since a bug there (e.g. the
	// UpstreamHost/*string nullable-column mapping) would only surface
	// against a real Postgres constraint, not a fake in-memory store.
	reg, err := helmRegistryStore.CreateRegistry(ctx, tenant.ID, "internal-charts", "charts-"+uniqueSlug()+".test")
	if err != nil {
		t.Fatalf("CreateRegistry: %v", err)
	}
	gotReg, err := helmRegistryStore.GetRegistryByHostname(ctx, reg.Hostname)
	if err != nil || gotReg.ID != reg.ID {
		t.Fatalf("GetRegistryByHostname: %v, %+v", err, gotReg)
	}
	if _, err := helmRegistryStore.GetRegistry(ctx, tenant.ID, reg.ID); err != nil {
		t.Fatalf("GetRegistry: %v", err)
	}

	organization2, err := orgStore.CreateOrganization(ctx, "Other Co", uniqueSlug())
	if err != nil {
		t.Fatalf("CreateOrganization (second tenant): %v", err)
	}
	tenant2, err := tenancyStore.CreateTenant(ctx, organization2.ID, "Other Co", uniqueSlug())
	if err != nil {
		t.Fatalf("CreateTenant (second tenant): %v", err)
	}
	if _, err := helmRegistryStore.CreateRegistry(ctx, tenant2.ID, "their-charts", reg.Hostname); !errors.Is(err, helmregistry.ErrHostnameTaken) {
		t.Fatalf("expected ErrHostnameTaken for a hostname already claimed by another tenant's registry, got %v", err)
	}
	// A mirror upstream claims the same hostname ledger — confirms the
	// claim is enforced across both tables, not just within
	// helm_registries itself.
	if _, err := upstreamStore.CreateUpstream(ctx, tenant2.ID, "collides", reg.Hostname, "registry-1.docker.io", "docker"); !errors.Is(err, upstream.ErrHostnameTaken) {
		t.Fatalf("expected upstream.ErrHostnameTaken for a hostname already claimed by a helm registry, got %v", err)
	}

	// The OCI tag->digest index (internal/manifesttag) round-trips and
	// repointing a tag is an upsert.
	tag, err := manifestTagStore.UpsertTag(ctx, reg.ID, "charts/mychart", "0.1.0", "sha256:"+strings.Repeat("a", 64), "application/vnd.oci.image.manifest.v1+json", 1024)
	if err != nil {
		t.Fatalf("UpsertTag: %v", err)
	}
	resolvedTag, err := manifestTagStore.ResolveTag(ctx, reg.ID, "charts/mychart", "0.1.0")
	if err != nil || resolvedTag.Digest != tag.Digest {
		t.Fatalf("ResolveTag: %v, %+v", err, resolvedTag)
	}
	newDigest := "sha256:" + strings.Repeat("b", 64)
	if _, err := manifestTagStore.UpsertTag(ctx, reg.ID, "charts/mychart", "0.1.0", newDigest, "application/vnd.oci.image.manifest.v1+json", 2048); err != nil {
		t.Fatalf("UpsertTag (repoint): %v", err)
	}
	resolvedTag, err = manifestTagStore.ResolveTag(ctx, reg.ID, "charts/mychart", "0.1.0")
	if err != nil || resolvedTag.Digest != newDigest {
		t.Fatalf("expected the repointed digest, got %v, %+v", err, resolvedTag)
	}
	tags, err := manifestTagStore.ListTags(ctx, reg.ID)
	if err != nil || len(tags) != 1 {
		t.Fatalf("ListTags: %v, %+v", err, tags)
	}
	if _, err := manifestTagStore.ResolveTag(ctx, reg.ID, "charts/mychart", "missing"); !errors.Is(err, manifesttag.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for an unknown tag, got %v", err)
	}

	// The classic index.yaml catalog (internal/helmchart) round-trips,
	// including the free-form Chart.yaml passthrough in Metadata.
	md := helmchart.Metadata{
		Name: "mychart", Version: "0.1.0", AppVersion: "1.2.3", Description: "a test chart",
		Rest: map[string]any{"name": "mychart", "version": "0.1.0", "keywords": []any{"test"}},
	}
	chart, err := helmChartStore.UpsertChart(ctx, reg.ID, md, "sha256:"+strings.Repeat("c", 64), 4096)
	if err != nil {
		t.Fatalf("UpsertChart: %v", err)
	}
	gotChart, err := helmChartStore.GetChart(ctx, reg.ID, "mychart", "0.1.0")
	if err != nil || gotChart.ContentDigest != chart.ContentDigest {
		t.Fatalf("GetChart: %v, %+v", err, gotChart)
	}
	if _, err := helmChartStore.UpsertChart(ctx, reg.ID, md, "sha256:"+strings.Repeat("d", 64), 8192); err != nil {
		t.Fatalf("UpsertChart (overwrite): %v", err)
	}
	gotChart, err = helmChartStore.GetChart(ctx, reg.ID, "mychart", "0.1.0")
	if err != nil || gotChart.ContentDigest != "sha256:"+strings.Repeat("d", 64) {
		t.Fatalf("expected the overwritten digest, got %v, %+v", err, gotChart)
	}
	charts, err := helmChartStore.ListCharts(ctx, reg.ID)
	if err != nil || len(charts) != 1 {
		t.Fatalf("ListCharts: %v, %+v", err, charts)
	}
	if err := helmChartStore.DeleteChart(ctx, reg.ID, "mychart", "0.1.0"); err != nil {
		t.Fatalf("DeleteChart: %v", err)
	}
	if _, err := helmChartStore.GetChart(ctx, reg.ID, "mychart", "0.1.0"); !errors.Is(err, helmchart.ErrNotFound) {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}

	// Deleting the registry cascades its hostname claim — a fresh
	// registry can reclaim the same hostname afterward.
	if err := helmRegistryStore.DeleteRegistry(ctx, tenant.ID, reg.ID); err != nil {
		t.Fatalf("DeleteRegistry: %v", err)
	}
	if _, err := helmRegistryStore.CreateRegistry(ctx, tenant2.ID, "their-charts", reg.Hostname); err != nil {
		t.Fatalf("expected the hostname to be reclaimable after DeleteRegistry, got %v", err)
	}
}

func uniqueSlug() string {
	return "acme-" + strconv.FormatInt(time.Now().UnixNano(), 36)
}
