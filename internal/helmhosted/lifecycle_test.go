package helmhosted_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/helmhosted"
	"github.com/kurra-dev/kurra/internal/ociregistry"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
	tombstonespg "github.com/kurra-dev/kurra/internal/tombstones/postgres"
)

func TestADigestPushAloneIsNotPublished(t *testing.T) {
	s := newStack(t)
	c := newChart(t, "mychart", "1.0.0", "a")
	other := newChart(t, "mychart", "1.0.0", "b")

	// Blobs and the manifest by digest, no tag yet.
	for _, blob := range [][]byte{c.config, c.archive} {
		start := s.do(s.regA.Hostname, http.MethodPost, "/v2/mychart/blobs/uploads/", "member", nil)
		s.do(s.regA.Hostname, http.MethodPut, start.Header().Get("Location")+"?digest="+sum(blob), "member", blob)
	}
	m := c.manifest(created1)
	if rec := s.do(s.regA.Hostname, http.MethodPut, "/v2/mychart/manifests/"+sum(m), "member", m, "Content-Type", ociregistry.MediaTypeOCIManifest); rec.Code != http.StatusCreated {
		t.Fatalf("manifest by digest = %d %s", rec.Code, rec.Body)
	}
	if got, _ := s.indexVersions(s.regA, "member"); len(got) != 0 {
		t.Fatalf("an untagged manifest is listed: %v", got)
	}
	if rec := s.classic(http.MethodGet, "/helm/"+s.regA.Slug+"/charts/mychart/mychart-1.0.0.tgz", "member", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("download of an unpublished version = %d", rec.Code)
	}
	// A push that stops there claims nothing: another chart can still take the
	// version.
	if rec := s.push(s.regA.Hostname, "member", "mychart", other, created1); rec.Code != http.StatusCreated {
		t.Fatalf("push of another chart as that version = %d %s", rec.Code, rec.Body)
	}
	if rec := s.do(s.regA.Hostname, http.MethodPut, "/v2/mychart/manifests/1.0.0", "member", m, "Content-Type", ociregistry.MediaTypeOCIManifest); rec.Code != http.StatusConflict {
		t.Fatalf("tagging the abandoned push after another took the version = %d %s", rec.Code, rec.Body)
	}
}

// Two clients tagging different archives as one chart version at the same
// moment both pass the checks. One must win and the other be refused before
// its tag moves, so the tag, the record and what index.yaml lists agree; a
// pull by tag must never serve a manifest the registry has no record of.
func TestConcurrentPushesOfOneVersionLeaveOneRecordedManifest(t *testing.T) {
	s := newStack(t)
	ctx := context.Background()

	for i := range 8 {
		name := fmt.Sprintf("race%d", i)
		charts := []chart{newChart(t, name, "1.0.0", "a"), newChart(t, name, "1.0.0", "b")}
		manifests := make([][]byte, len(charts))
		for j, c := range charts {
			for _, blob := range [][]byte{c.config, c.archive} {
				start := s.do(s.regA.Hostname, http.MethodPost, "/v2/"+name+"/blobs/uploads/", "member", nil)
				if put := s.do(s.regA.Hostname, http.MethodPut, start.Header().Get("Location")+"?digest="+sum(blob), "member", blob); put.Code != http.StatusCreated {
					t.Fatalf("blob upload = %d %s", put.Code, put.Body)
				}
			}
			manifests[j] = c.manifest(created1)
		}

		var wg sync.WaitGroup
		start := make(chan struct{})
		codes := make([]int, len(charts))
		for j := range charts {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				codes[j] = s.do(s.regA.Hostname, http.MethodPut, "/v2/"+name+"/manifests/1.0.0", "member", manifests[j],
					"Content-Type", ociregistry.MediaTypeOCIManifest).Code
			}()
		}
		close(start)
		wg.Wait()

		won := -1
		for j, code := range codes {
			switch code {
			case http.StatusCreated:
				if won != -1 {
					t.Fatalf("%s: both pushes succeeded: %v", name, codes)
				}
				won = j
			case http.StatusConflict:
			default:
				t.Fatalf("%s: push %d = %d", name, j, code)
			}
		}
		if won == -1 {
			t.Fatalf("%s: no push succeeded: %v", name, codes)
		}

		live, ok, err := s.charts.LiveVersion(ctx, s.tenantID, s.regA.ID, name, "1.0.0")
		if err != nil || !ok {
			t.Fatalf("%s: the pushed version is not live: %v %v", name, ok, err)
		}
		if live.ManifestDigest != sum(manifests[won]) {
			t.Fatalf("%s: live manifest %s is not the winner's %s", name, live.ManifestDigest, sum(manifests[won]))
		}
		pulled := s.do(s.regA.Hostname, http.MethodGet, "/v2/"+name+"/manifests/1.0.0", "member", nil)
		if got := pulled.Header().Get("Docker-Content-Digest"); pulled.Code != http.StatusOK || got != live.ManifestDigest {
			t.Fatalf("%s: a pull by tag serves %s (%d), the recorded manifest is %s", name, got, pulled.Code, live.ManifestDigest)
		}
	}
}

// A claim taken for a push whose manifest could not be stored is given back,
// leaving nothing that blocks the chart name or version.
func TestStoreForgetGivesBackAClaim(t *testing.T) {
	s := newStack(t)
	ctx := context.Background()
	v := helmhosted.Version{
		TenantID: s.tenantID, RegistryID: s.regA.ID, Name: "forgotten", Version: "1.0.0", VersionKey: "1.0.0", Repo: "a/forgotten", Tag: "1.0.0",
		ManifestDigest: sum([]byte("m1")), ChartDigest: sum([]byte("chart")), ChartSize: 5, Metadata: map[string]any{"name": "forgotten"},
	}
	if err := s.charts.Record(ctx, v); err != nil {
		t.Fatal(err)
	}
	if err := s.charts.Forget(ctx, v); err != nil {
		t.Fatal(err)
	}
	if vs, err := s.charts.Versions(ctx, s.tenantID, s.regA.ID, "forgotten", "1.0.0"); err != nil || len(vs) != 0 {
		t.Fatalf("versions after forgetting the only push = %v %v", vs, err)
	}
	if _, bound, _ := s.charts.ChartRepo(ctx, s.tenantID, s.regA.ID, "forgotten"); bound {
		t.Fatal("the name is still bound to a repository after its only push was forgotten")
	}
	if err := s.charts.Forget(ctx, v); err != nil {
		t.Fatalf("forgetting a push that is not recorded: %v", err)
	}

	// Another push of the name keeps the binding.
	other := v
	other.ManifestDigest = sum([]byte("m2"))
	if err := s.charts.Record(ctx, v); err != nil {
		t.Fatal(err)
	}
	if err := s.charts.Record(ctx, other); err != nil {
		t.Fatal(err)
	}
	if err := s.charts.Forget(ctx, other); err != nil {
		t.Fatal(err)
	}
	if repo, bound, err := s.charts.ChartRepo(ctx, s.tenantID, s.regA.ID, "forgotten"); err != nil || !bound || repo != "a/forgotten" {
		t.Fatalf("chart repo after forgetting one of two pushes = %q %v %v", repo, bound, err)
	}
	if vs, _ := s.charts.Versions(ctx, s.tenantID, s.regA.ID, "forgotten", "1.0.0"); len(vs) != 1 {
		t.Fatalf("versions = %v, want the one that was kept", vs)
	}
}

func TestStoreBindsNamesAndComparesContent(t *testing.T) {
	s := newStack(t)
	ctx := context.Background()
	v := helmhosted.Version{
		TenantID: s.tenantID, RegistryID: s.regA.ID, Name: "mychart", Version: "1.0.0", VersionKey: "1.0.0", Repo: "a/mychart", Tag: "1.0.0",
		ManifestDigest: sum([]byte("m1")), ChartDigest: sum([]byte("chart")), ChartSize: 5, Metadata: map[string]any{"name": "mychart"},
	}
	if err := s.charts.Record(ctx, v); err != nil {
		t.Fatal(err)
	}
	if err := s.charts.Record(ctx, v); err != nil {
		t.Fatalf("recording the same push again: %v", err)
	}
	// Another manifest of the same chart is another push of the version.
	again := v
	again.ManifestDigest, again.ProvDigest = sum([]byte("m2")), sum([]byte("prov"))
	if err := s.charts.Record(ctx, again); err != nil {
		t.Fatal(err)
	}
	vs, err := s.charts.Versions(ctx, s.tenantID, s.regA.ID, "mychart", "1.0.0")
	if err != nil || len(vs) != 2 {
		t.Fatalf("versions = %v %v", vs, err)
	}
	// Other content for the version, or another repository for the name.
	other := v
	other.ManifestDigest, other.ChartDigest = sum([]byte("m3")), sum([]byte("other chart"))
	if err := s.charts.Record(ctx, other); !errors.Is(err, helmhosted.ErrVersionConflict) {
		t.Fatalf("other content: %v", err)
	}
	elsewhere := v
	elsewhere.Repo = "b/mychart"
	elsewhere.ManifestDigest = sum([]byte("m4"))
	if err := s.charts.Record(ctx, elsewhere); !errors.Is(err, helmhosted.ErrRepoBound) {
		t.Fatalf("other repository: %v", err)
	}
	if repo, bound, err := s.charts.ChartRepo(ctx, s.tenantID, s.regA.ID, "mychart"); err != nil || !bound || repo != "a/mychart" {
		t.Fatalf("chart repo = %q %v %v", repo, bound, err)
	}
	// Rows belong to the registry: another one has none.
	if _, bound, _ := s.charts.ChartRepo(ctx, s.tenantID, s.regB.ID, "mychart"); bound {
		t.Fatal("a name is bound in another registry")
	}
	if got, ok, err := s.charts.ByManifest(ctx, s.tenantID, s.regA.ID, "a/mychart", sum([]byte("m2"))); err != nil || !ok || got.ProvDigest == "" || got.Metadata["name"] != "mychart" {
		t.Fatalf("by manifest = %+v %v %v", got, ok, err)
	}
	if _, ok, _ := s.charts.ByManifest(ctx, s.tenantID, s.regB.ID, "a/mychart", sum([]byte("m2"))); ok {
		t.Fatal("a push is found through another registry")
	}
}

func TestChartNamesAnswerTheNamespaceQuestions(t *testing.T) {
	s := newStack(t)
	ctx := context.Background()
	if rec := s.push(s.regA.Hostname, "member", "mychart", newChart(t, "mychart", "1.0.0", "a"), created1); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	// Another registry of the organization asks whether it may reserve the name.
	found, ok, err := s.handler.FindHostedName(ctx, reservations.ScopeTenant, s.tenantID, []string{"my*"}, s.regB.ID)
	if err != nil || !ok || found.Name != "mychart" || found.RegistryID != s.regA.ID {
		t.Fatalf("name held elsewhere = %+v %v %v", found, ok, err)
	}
	if _, ok, err := s.handler.FindHostedName(ctx, reservations.ScopeTenant, s.tenantID, []string{"my*"}, s.regA.ID); err != nil || ok {
		t.Fatalf("a registry is told its own name is taken: %v %v", ok, err)
	}
	if _, ok, _ := s.handler.FindHostedName(ctx, reservations.ScopeTenant, s.tenantID, []string{"other*"}, s.regB.ID); ok {
		t.Fatal("an unrelated name is taken")
	}
	// A name is purged when no manifest of it is left.
	purged, err := s.handler.AllVersionsPurged(ctx, s.tenantID, ecosystem.Helm, "mychart")
	if err != nil || purged {
		t.Fatalf("purged with a live chart = %v %v", purged, err)
	}
	if purged, _ := s.handler.AllVersionsPurged(ctx, s.tenantID, ecosystem.Docker, "mychart"); purged {
		t.Fatal("another ecosystem's question is answered")
	}
}

func TestPurgingARegistryDeletesItsRows(t *testing.T) {
	s := newStack(t)
	ctx := context.Background()
	if rec := s.push(s.regA.Hostname, "member", "mychart", newChart(t, "mychart", "1.0.0", "a"), created1); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	if rec := s.push(s.regB.Hostname, "member", "mychart", newChart(t, "mychart", "1.0.0", "a"), created1); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	hook := helmhosted.NewPurgeHook(s.charts, s.meta, nil)
	if hook.Ecosystem() != string(ecosystem.Helm) {
		t.Fatalf("hook ecosystem = %q", hook.Ecosystem())
	}
	for range 2 { // a purge that is repeated deletes nothing more
		if err := hook.PurgeRegistry(ctx, s.regA); err != nil {
			t.Fatal(err)
		}
	}
	if live, _ := s.charts.Live(ctx, s.tenantID, s.regA.ID); len(live) != 0 {
		t.Fatalf("live charts after the purge: %v", live)
	}
	if _, bound, _ := s.charts.ChartRepo(ctx, s.tenantID, s.regA.ID, "mychart"); bound {
		t.Fatal("a name is still bound")
	}
	if exists, _ := s.meta.RepoExists(ctx, ociregistry.Scope{TenantID: s.tenantID, RegistryID: s.regA.ID}, "mychart"); exists {
		t.Fatal("the OCI rows are left")
	}
	// Another registry is untouched.
	if live, _ := s.charts.Live(ctx, s.tenantID, s.regB.ID); len(live) != 1 {
		t.Fatalf("another registry's live charts: %v", live)
	}
}

func TestGarbageCollectionFindsHelmRegistriesAndMakesPurgedTombstonesPermanent(t *testing.T) {
	s := newStack(t)
	ctx := context.Background()
	c := newChart(t, "mychart", "1.0.0", "a")
	if rec := s.push(s.regA.Hostname, "member", "mychart", c, created1); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}

	// The housekeeping job lists hosted Helm registries with the Docker ones.
	var seen bool
	after := ""
	for {
		page, err := s.meta.HostedRegistries(ctx, after, 100)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range page {
			if r.ID == s.regA.ID {
				seen = r.Ecosystem == ecosystem.Helm
			}
		}
		if len(page) < 100 {
			break
		}
		after = page[len(page)-1].ID
	}
	if !seen {
		t.Fatal("garbage collection does not look after hosted Helm registries")
	}

	// A removed version is tombstoned as restorable; once the retention purge
	// deletes its manifest the tombstone becomes permanent.
	body := map[string]any{"name": "mychart", "version": "1.0.0"}
	if rec := s.api(http.MethodPost, "/registries/"+s.regA.ID+"/helm-charts/remove", "admin", body); rec.Code != http.StatusOK {
		t.Fatalf("remove = %d %s", rec.Code, rec.Body)
	}
	tombs := tombstonespg.New(s.database)
	s.handler.Purged(ctx, s.regA, []ociregistry.RepoManifest{{Repo: "mychart", Digest: sum(c.manifest(created1))}})
	cleared, err := tombs.ClearRemoved(ctx, s.tenantID, s.regA.ID, ecosystem.Helm, "mychart", "1.0.0")
	if err != nil || cleared {
		t.Fatalf("a purged tombstone was cleared: %v %v", cleared, err)
	}
	if gone, err := tombs.IsTombstoned(ctx, s.tenantID, s.regA.ID, ecosystem.Helm, "mychart", "1.0.0"); err != nil || !gone {
		t.Fatalf("tombstoned = %v %v", gone, err)
	}
	// A manifest of no chart is not anyone's tombstone.
	s.handler.Purged(ctx, s.regA, []ociregistry.RepoManifest{{Repo: "mychart", Digest: sum([]byte("not a chart"))}})
	wantOCIError(t, s.push(s.regA.Hostname, "member", "mychart", c, created2), http.StatusConflict, "DENIED", "removed")
}

func TestHostnameRegistriesAndTheirSlugAreOneRegistryForTheClassicRepository(t *testing.T) {
	s := newStack(t)
	// The hostname registry is also found by its slug, and the slug of a
	// registry cannot be reused for a path-addressed one of the tenant.
	if rec := s.classic(http.MethodGet, "/helm/"+s.regA.Slug+"/index.yaml", "member", nil); rec.Code != http.StatusOK {
		t.Fatalf("index by slug = %d", rec.Code)
	}
	_, err := s.regs.Create(context.Background(), registries.Registry{TenantID: s.tenantID, Ecosystem: ecosystem.Helm, Kind: registries.KindHosted,
		Slug: s.regA.Slug, DisplayName: "again"})
	if !errors.Is(err, registries.ErrConflict) {
		t.Fatalf("a slug used by a hostname registry was reused: %v", err)
	}
	// The repository URL of an OCI registry is its hostname, a classic-only
	// one is addressed by path.
	if s.regA.Hostname == "" || !strings.HasSuffix(s.regA.Hostname, "."+baseDomain) || s.regC.Hostname != "" {
		t.Fatalf("hostnames: %q %q", s.regA.Hostname, s.regC.Hostname)
	}
}
