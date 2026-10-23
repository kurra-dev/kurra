package helmhosted_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/helmhosted"
	"github.com/kurra-dev/kurra/internal/ociregistry"
	"github.com/kurra-dev/kurra/internal/ociregistry/gc"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/storage"
	tombstonespg "github.com/kurra-dev/kurra/internal/tombstones/postgres"
)

// ageRemovals moves the removal of every manifest of the registry back by days.
func (s *stack) ageRemovals(reg registries.Registry, days int) {
	s.t.Helper()
	_, err := s.database.ExecContext(context.Background(),
		"UPDATE oci_repo_manifests SET removed_at = removed_at - make_interval(days => ?) WHERE registry_id = ? AND removed_at IS NOT NULL", days, reg.ID)
	if err != nil {
		s.t.Fatalf("age the removals: %v", err)
	}
}

// onlyRegistries lists just the registries a test made, so a collection run
// never touches rows of other tenants in a shared database.
type onlyRegistries []registries.Registry

func (o onlyRegistries) HostedRegistries(_ context.Context, after string, _ int) ([]registries.Registry, error) {
	var out []registries.Registry
	for _, r := range o {
		if r.ID > after {
			out = append(out, r)
		}
	}
	return out, nil
}

func TestRestoreEndsWithTheRetentionPeriodAndCollectionMakesTheTombstonePermanent(t *testing.T) {
	s := newStack(t)
	ctx := context.Background()
	c := newChart(t, "mychart", "1.0.0", "a")
	if rec := s.push(s.regA.Hostname, "member", "mychart", c, created1); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	path := "/registries/" + s.regA.ID + "/helm-charts"
	body := map[string]any{"name": "mychart", "version": "1.0.0"}
	if rec := s.api(http.MethodPost, path+"/remove", "admin", body); rec.Code != http.StatusOK {
		t.Fatalf("remove = %d %s", rec.Code, rec.Body)
	}

	// Inside the retention period a restore works; a later removal starts it afresh.
	s.ageRemovals(s.regA, 29)
	if rec := s.api(http.MethodPost, path+"/restore", "admin", body); rec.Code != http.StatusOK {
		t.Fatalf("restore inside the retention period = %d %s", rec.Code, rec.Body)
	}
	if rec := s.api(http.MethodPost, path+"/remove", "admin", body); rec.Code != http.StatusOK {
		t.Fatalf("second removal = %d %s", rec.Code, rec.Body)
	}

	// Past it, a restore is refused, the version stays refused for publishing
	// and the tombstone is still the restorable kind.
	s.ageRemovals(s.regA, 31)
	if rec := s.api(http.MethodPost, path+"/restore", "admin", body); rec.Code != http.StatusConflict {
		t.Fatalf("restore after the retention period = %d %s", rec.Code, rec.Body)
	}
	wantOCIError(t, s.push(s.regA.Hostname, "member", "mychart", c, created2), http.StatusConflict, "DENIED", "removed")

	// Collection purges what is past its retention in this registry and
	// tells the Helm handler, which makes the tombstone permanent.
	content := func(context.Context, string) (storage.Store, error) { return s.bucket, nil }
	job := &gc.Job{Registries: onlyRegistries{s.regA}, Meta: s.meta, Content: content, OnPurged: s.handler.Purged}
	res, err := job.Run(ctx)
	if err != nil || len(res.Purged) != 1 {
		t.Fatalf("collection = %+v, %v", res, err)
	}
	tombs := tombstonespg.New(s.database)
	if cleared, err := tombs.ClearRemoved(ctx, s.tenantID, s.regA.ID, ecosystem.Helm, "mychart", "1.0.0"); err != nil || cleared {
		t.Fatalf("a purged tombstone was cleared: %v %v", cleared, err)
	}
	if rec := s.api(http.MethodPost, path+"/restore", "admin", body); rec.Code != http.StatusConflict {
		t.Fatalf("restore of a purged version = %d %s", rec.Code, rec.Body)
	}
	wantOCIError(t, s.push(s.regA.Hostname, "member", "mychart", c, created2), http.StatusConflict, "DENIED", "removed")
}

func TestARemovalHoldsForEverySpellingOfTheVersion(t *testing.T) {
	s := newStack(t)
	built := newChart(t, "mychart", "1.0.0+build.1", "a")
	if rec := s.push(s.regA.Hostname, "member", "mychart", built, created1); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	path := "/registries/" + s.regA.ID + "/helm-charts"
	if rec := s.api(http.MethodPost, path+"/remove", "admin", map[string]any{"name": "mychart", "version": "1.0.0+build.1"}); rec.Code != http.StatusOK {
		t.Fatalf("remove = %d %s", rec.Code, rec.Body)
	}
	// Build metadata does not make another version: neither the plain version
	// nor another build can be published, with other content or the same.
	for _, v := range []string{"1.0.0", "1.0.0+build.2", "1.0.0+build.1"} {
		wantOCIError(t, s.push(s.regA.Hostname, "member", "mychart", newChart(t, "mychart", v, "other"), created2), http.StatusConflict, "DENIED", "removed")
	}
	if rec := s.chartMuseumUpload(s.regA, "member", newChart(t, "mychart", "1.0.0", "other").archive, nil); rec.Code != http.StatusConflict {
		t.Fatalf("upload of another spelling = %d %s", rec.Code, rec.Body)
	}
	// Restoring under another spelling brings the version back and clears the key.
	if rec := s.api(http.MethodPost, path+"/restore", "admin", map[string]any{"name": "mychart", "version": "1.0.0"}); rec.Code != http.StatusOK {
		t.Fatalf("restore under another spelling = %d %s", rec.Code, rec.Body)
	}
	if got, _ := s.indexVersions(s.regA, "member"); strings.Join(got["mychart"], " ") != "1.0.0+build.1" {
		t.Fatalf("index after the restore = %v", got)
	}
}

func TestDeletingAManifestByDigestRemovesTheVersionAndTombstonesIt(t *testing.T) {
	s := newStack(t)
	c := newChart(t, "mychart", "1.0.0", "a")
	if rec := s.push(s.regA.Hostname, "member", "mychart", c, created1); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	if rec := s.do(s.regA.Hostname, http.MethodDelete, "/v2/mychart/manifests/"+sum(c.manifest(created1)), "admin", nil); rec.Code != http.StatusAccepted {
		t.Fatalf("delete by digest = %d %s", rec.Code, rec.Body)
	}
	if got, _ := s.indexVersions(s.regA, "member"); len(got["mychart"]) != 0 {
		t.Fatalf("index = %v", got)
	}
	// A different manifest of the same version is refused too: the tombstone
	// is on the chart's name and version, not on a digest.
	wantOCIError(t, s.push(s.regA.Hostname, "member", "mychart", c, created2), http.StatusConflict, "DENIED", "removed")
	wantOCIError(t, s.push(s.regA.Hostname, "member", "mychart", c.withProv("sig"), created2), http.StatusConflict, "DENIED", "removed")
}

func TestARemovedVersionCannotComeBackUnderAnotherRepositoryPath(t *testing.T) {
	s := newStack(t)
	c := newChart(t, "mychart", "1.0.0", "a")
	if rec := s.push(s.regA.Hostname, "member", "team-a/mychart", c, created1); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	if rec := s.api(http.MethodPost, "/registries/"+s.regA.ID+"/helm-charts/remove", "admin", map[string]any{"name": "mychart", "version": "1.0.0"}); rec.Code != http.StatusOK {
		t.Fatalf("remove = %d %s", rec.Code, rec.Body)
	}
	for _, repo := range []string{"team-a/mychart", "team-b/mychart", "mychart"} {
		if rec := s.push(s.regA.Hostname, "member", repo, c, created2); rec.Code != http.StatusConflict {
			t.Fatalf("push to %s = %d %s", repo, rec.Code, rec.Body)
		}
	}
	// The key is the chart name and version, whatever the path: the store's
	// tombstone answers for the name alone.
	tombs := tombstonespg.New(s.database)
	if gone, err := tombs.IsTombstoned(context.Background(), s.tenantID, s.regA.ID, ecosystem.Helm, "mychart", "1.0.0"); err != nil || !gone {
		t.Fatalf("tombstoned = %v %v", gone, err)
	}
}

func TestPurgingARegistryKeepsTheTombstonesOfItsChartVersions(t *testing.T) {
	s := newStack(t)
	ctx := context.Background()
	c := newChart(t, "mychart", "1.0.0", "a")
	if rec := s.push(s.regA.Hostname, "member", "mychart", c, created1); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	if rec := s.api(http.MethodPost, "/registries/"+s.regA.ID+"/helm-charts/remove", "admin", map[string]any{"name": "mychart", "version": "1.0.0"}); rec.Code != http.StatusOK {
		t.Fatalf("remove = %d %s", rec.Code, rec.Body)
	}
	hook := helmhosted.NewPurgeHook(s.charts, s.meta, nil)
	if err := hook.PurgeRegistry(ctx, s.regA); err != nil {
		t.Fatal(err)
	}
	tombs := tombstonespg.New(s.database)
	if gone, err := tombs.IsTombstoned(ctx, s.tenantID, s.regA.ID, ecosystem.Helm, "mychart", "1.0.0"); err != nil || !gone {
		t.Fatalf("the tombstone did not survive the registry purge: %v %v", gone, err)
	}
	if _, bound, _ := s.charts.ChartRepo(ctx, s.tenantID, s.regA.ID, "mychart"); bound {
		t.Fatal("the chart name is still bound")
	}
	if exists, _ := s.meta.RepoExists(ctx, ociregistry.Scope{TenantID: s.tenantID, RegistryID: s.regA.ID}, "mychart"); exists {
		t.Fatal("the OCI rows are left")
	}
}

func TestAnotherTenantCannotRemoveRestoreOrPurgeChartVersions(t *testing.T) {
	s := newStack(t)
	c := newChart(t, "mychart", "1.0.0", "a")
	if rec := s.push(s.regA.Hostname, "member", "mychart", c, created1); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	path := "/registries/" + s.regA.ID + "/helm-charts"
	body := map[string]any{"name": "mychart", "version": "1.0.0"}
	for _, op := range []string{"remove", "restore", "purge"} {
		if rec := s.api(http.MethodPost, path+"/"+op, s.stranger, body); rec.Code != http.StatusForbidden && rec.Code != http.StatusNotFound {
			t.Fatalf("%s by another tenant's administrator = %d %s", op, rec.Code, rec.Body)
		}
	}
	if rec := s.classic(http.MethodDelete, "/helm/"+s.regA.Slug+"/api/charts/mychart/1.0.0", s.stranger, nil); rec.Code == http.StatusOK {
		t.Fatalf("ChartMuseum delete by another tenant = %d", rec.Code)
	}
	if got, _ := s.indexVersions(s.regA, "member"); strings.Join(got["mychart"], " ") != "1.0.0" {
		t.Fatalf("the version did not survive: %v", got)
	}
}
