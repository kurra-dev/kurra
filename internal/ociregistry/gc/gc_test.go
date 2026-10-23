package gc_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/ociregistry"
	"github.com/kurra-dev/kurra/internal/ociregistry/gc"
	"github.com/kurra-dev/kurra/internal/ociregistry/memory"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
)

type lister []registries.Registry

func (l lister) HostedRegistries(_ context.Context, after string, limit int) ([]registries.Registry, error) {
	var out []registries.Registry
	for _, r := range l {
		if r.ID > after && len(out) < limit {
			out = append(out, r)
		}
	}
	return out, nil
}

type auditSpy struct {
	mu     sync.Mutex
	events []audit.Event
}

func (a *auditSpy) Record(_ context.Context, e audit.Event) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.events = append(a.events, e)
	return nil
}

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(h[:])
}

type world struct {
	meta   *memory.Store
	bucket *memstore.Store
	clock  time.Time
}

func (w *world) engine(t *testing.T, reg registries.Registry) *ociregistry.Engine {
	t.Helper()
	e, err := ociregistry.New(ociregistry.Config{
		TenantID: reg.TenantID, RegistryID: reg.ID, Meta: w.meta, Blobs: ociregistry.NewBlobStore(w.bucket),
		Now: func() time.Time { return w.clock },
	})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func (w *world) push(t *testing.T, e *ociregistry.Engine, repo, tag, seed string) string {
	t.Helper()
	cfg, layer := []byte(`{"seed":"`+seed+`"}`), []byte("layer "+seed)
	for _, d := range [][]byte{cfg, layer} {
		if _, err := e.PutBlob(context.Background(), repo, sum(d), bytes.NewReader(d)); err != nil {
			t.Fatal(err)
		}
	}
	body := fmt.Sprintf(`{"schemaVersion":2,"mediaType":%q,"config":{"mediaType":"application/vnd.oci.image.config.v1+json","digest":%q,"size":%d},"layers":[{"mediaType":"application/vnd.oci.image.layer.v1.tar","digest":%q,"size":%d}]}`,
		ociregistry.MediaTypeOCIManifest, sum(cfg), len(cfg), sum(layer), len(layer))
	ref := tag
	if ref == "" {
		ref = sum([]byte(body))
	}
	if _, err := e.PutManifest(context.Background(), repo, ref, "", []byte(body)); err != nil {
		t.Fatal(err)
	}
	return sum([]byte(body))
}

func (w *world) job(regs lister, aud *auditSpy) *gc.Job {
	j := &gc.Job{
		Registries: regs, Meta: w.meta,
		Content: func(context.Context, string) (storage.Store, error) { return w.bucket, nil },
		Now:     func() time.Time { return w.clock },
	}
	if aud != nil {
		j.Auditor = aud
	}
	return j
}

func newWorld() *world {
	return &world{meta: memory.New(), bucket: memstore.New(), clock: time.Now().UTC()}
}

func hosted(settings map[string]any) registries.Registry {
	return registries.Registry{
		ID: uuid.NewString(), TenantID: uuid.NewString(), Ecosystem: ecosystem.Docker, Kind: registries.KindHosted,
		RetentionDays: 30, Settings: settings,
	}
}

func TestRunPurgesRemovedImagesAfterRetentionAndAuditsThem(t *testing.T) {
	w := newWorld()
	reg := hosted(nil)
	e := w.engine(t, reg)
	keep := w.push(t, e, "app", "v1", "keep")
	gone := w.push(t, e, "app", "v2", "gone")
	if _, err := e.RemoveManifests(context.Background(), "app", gone, "user-1", ""); err != nil {
		t.Fatal(err)
	}
	aud := &auditSpy{}
	job := w.job(lister{reg}, aud)

	res, err := job.Run(context.Background())
	if err != nil || len(res.Purged) != 0 || res.Registries != 1 {
		t.Fatalf("run inside the retention period = %+v, %v", res, err)
	}

	w.clock = w.clock.Add(31 * 24 * time.Hour)
	res, err = job.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Purged) != 1 || res.Purged[0].Digest != gone || res.Blobs != 2 || res.Objects != 3 || res.Failed != 0 {
		t.Fatalf("run after the retention period = %+v", res)
	}
	if _, err := e.StatManifest(context.Background(), "app", keep); err != nil {
		t.Fatalf("the live image: %v", err)
	}
	if w.bucket.Len() != 3 {
		t.Fatalf("%d objects left, want the live image's 3", w.bucket.Len())
	}
	if len(aud.events) != 1 {
		t.Fatalf("audit events = %+v", aud.events)
	}
	ev := aud.events[0]
	if ev.Action != audit.ActionHostedPurge || ev.Actor != ociregistry.GCActor || ev.TenantID != reg.TenantID ||
		!strings.Contains(ev.Detail, gone) || !strings.Contains(ev.Detail, "registry_id="+reg.ID) || !strings.Contains(ev.Detail, "via=retention") {
		t.Fatalf("audit event = %+v", ev)
	}
	// A later run has nothing left to do.
	res, err = job.Run(context.Background())
	if err != nil || len(res.Purged)+res.Objects+res.Links != 0 {
		t.Fatalf("second run = %+v, %v", res, err)
	}
}

func TestRunCleansUntaggedImagesOnlyWhereThePolicyAsks(t *testing.T) {
	w := newWorld()
	policy := hosted(map[string]any{"untagged_retention_days": float64(7)})
	plain := hosted(nil)
	var loose []string
	for _, reg := range []registries.Registry{policy, plain} {
		e := w.engine(t, reg)
		w.push(t, e, "app", "v1", "tagged")
		loose = append(loose, w.push(t, e, "app", "", "loose"))
	}
	aud := &auditSpy{}
	job := w.job(lister{policy, plain}, aud)
	w.clock = w.clock.Add(8 * 24 * time.Hour)

	res, err := job.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Cleaned) != 1 || res.Cleaned[0].Digest != loose[0] || res.Cleaned[0].Tombstoned {
		t.Fatalf("cleaned = %+v, want the policy registry's untagged image without a tombstone", res.Cleaned)
	}
	if _, err := w.engine(t, policy).StatManifest(context.Background(), "app", loose[0]); err == nil {
		t.Fatal("the cleaned image is still served")
	}
	if _, err := w.engine(t, plain).StatManifest(context.Background(), "app", loose[1]); err != nil {
		t.Fatalf("an untagged image of a registry without the policy: %v", err)
	}
	if len(aud.events) != 1 || aud.events[0].Action != audit.ActionHostedCleanup || aud.events[0].TenantID != policy.TenantID {
		t.Fatalf("audit events = %+v", aud.events)
	}
}

// One registry whose storage is unavailable, or whose run fails, does not
// stop the others; a tenant without a bucket is skipped.
func TestRunContinuesPastAFailingRegistry(t *testing.T) {
	w := newWorld()
	good, noBucket := hosted(nil), hosted(nil)
	e := w.engine(t, good)
	gone := w.push(t, e, "app", "v1", "gone")
	if _, err := e.RemoveManifests(context.Background(), "app", gone, "user-1", ""); err != nil {
		t.Fatal(err)
	}
	w.clock = w.clock.Add(31 * 24 * time.Hour)
	job := w.job(lister{noBucket, good}, nil)
	job.Content = func(_ context.Context, tenantID string) (storage.Store, error) {
		if tenantID == noBucket.TenantID {
			return nil, errors.New("no bucket")
		}
		return w.bucket, nil
	}
	res, err := job.Run(context.Background())
	if err != nil || res.Registries != 2 || len(res.Purged) != 1 {
		t.Fatalf("run = %+v, %v", res, err)
	}
}

func TestRunPagesThroughEveryRegistry(t *testing.T) {
	w := newWorld()
	var regs lister
	for i := 0; i < 230; i++ {
		regs = append(regs, hosted(nil))
	}
	// The lister contract is id order.
	sorted := lister{}
	for _, r := range regs {
		sorted = append(sorted, r)
	}
	sortByID(sorted)
	res, err := w.job(sorted, nil).Run(context.Background())
	if err != nil || res.Registries != 230 {
		t.Fatalf("run = %+v, %v; want every registry looked at", res, err)
	}
}

func sortByID(l lister) {
	for i := 1; i < len(l); i++ {
		for j := i; j > 0 && l[j].ID < l[j-1].ID; j-- {
			l[j], l[j-1] = l[j-1], l[j]
		}
	}
}

func TestRunStopsWhenTheContextEnds(t *testing.T) {
	w := newWorld()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := w.job(lister{hosted(nil)}, nil).Run(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestGracePeriodComesFromTheRegistrySettings(t *testing.T) {
	w := newWorld()
	short := hosted(map[string]any{"gc_grace_hours": float64(2)})
	long := hosted(map[string]any{"gc_grace_hours": float64(100)})
	orphan := []byte("orphan")
	for _, reg := range []registries.Registry{short, long} {
		if _, err := w.engine(t, reg).PutBlob(context.Background(), "app", sum(orphan), bytes.NewReader(orphan)); err != nil {
			t.Fatal(err)
		}
	}
	w.clock = w.clock.Add(48 * time.Hour)
	res, err := w.job(lister{short, long}, nil).Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.Blobs != 1 || res.Links != 1 {
		t.Fatalf("run = %+v, want only the short-grace registry's orphan collected", res)
	}
	if _, err := w.engine(t, long).StatBlob(context.Background(), "app", sum(orphan)); err != nil {
		t.Fatalf("blob inside its grace period: %v", err)
	}
}
