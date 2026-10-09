package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
)

func decodeRegistry(t *testing.T, body []byte) registries.Registry {
	t.Helper()
	var r registries.Registry
	if err := json.Unmarshal(body, &r); err != nil {
		t.Fatalf("decode %q: %v", body, err)
	}
	return r
}

func (e *registryEnv) putContent(t *testing.T, keys ...string) {
	t.Helper()
	m := e.content.(*memstore.Store)
	for _, k := range keys {
		if _, err := m.Put(t.Context(), k, strings.NewReader("data")); err != nil {
			t.Fatalf("put %s: %v", k, err)
		}
	}
}

func (e *registryEnv) hasContent(t *testing.T, key string) bool {
	t.Helper()
	ok, err := e.content.Exists(t.Context(), key)
	if err != nil {
		t.Fatalf("exists %s: %v", key, err)
	}
	return ok
}

func TestRegistries_RetentionDays(t *testing.T) {
	e := newRegistryEnv(t)

	if r := e.mustCreate(t, mirrorBody("a")); r.RetentionDays != 30 {
		t.Fatalf("default retention = %d, want 30", r.RetentionDays)
	}
	body := mirrorBody("b")
	body["retention_days"] = 90
	r := e.mustCreate(t, body)
	if r.RetentionDays != 90 {
		t.Fatalf("retention = %d, want 90", r.RetentionDays)
	}

	for _, days := range []int{0, -1, 3651} {
		bad := mirrorBody("bad")
		bad["retention_days"] = days
		rec := e.do(http.MethodPost, registriesPath, "tok-admin", bad)
		if rec.Code != http.StatusUnprocessableEntity || decodeErr(t, rec).Error.Details[0].Field != "retention_days" {
			t.Errorf("create with %d: %d %s", days, rec.Code, rec.Body.String())
		}
		rec = e.do(http.MethodPatch, registriesPath+"/"+r.ID, "tok-admin", map[string]any{"retention_days": days})
		if rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("patch with %d: %d %s", days, rec.Code, rec.Body.String())
		}
	}
	for _, days := range []int{1, 3650} {
		rec := e.do(http.MethodPatch, registriesPath+"/"+r.ID, "tok-admin", map[string]any{"retention_days": days})
		if rec.Code != http.StatusOK || decodeRegistry(t, rec.Body.Bytes()).RetentionDays != days {
			t.Errorf("patch with %d: %d %s", days, rec.Code, rec.Body.String())
		}
	}
	last := e.audit.events[len(e.audit.events)-1]
	if !strings.Contains(last.Detail, "changed=retention_days") {
		t.Errorf("update audit detail = %q", last.Detail)
	}
}

func TestRegistries_Restore(t *testing.T) {
	e := newRegistryEnv(t)
	r := e.mustCreate(t, mirrorBody("npmjs"))
	restore := registriesPath + "/" + r.ID + "/restore"

	// An active registry cannot be restored.
	if rec := e.do(http.MethodPost, restore, "tok-admin", nil); rec.Code != http.StatusConflict {
		t.Fatalf("restore active: %d %s", rec.Code, rec.Body.String())
	}

	e.do(http.MethodDelete, registriesPath+"/"+r.ID, "tok-admin", nil)

	// Writers only; tenant-scoped.
	if rec := e.do(http.MethodPost, restore, "tok-publisher", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("restore as publisher: %d", rec.Code)
	}
	if rec := e.do(http.MethodPost, restore, "tok-purge-only", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("restore with hard_delete only: %d", rec.Code)
	}
	if rec := e.do(http.MethodPost, restore, "tok-admin-t2", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("restore via t2 on t1 path: %d", rec.Code)
	}
	if rec := e.do(http.MethodPost, "/api/v1/tenants/t2/registries/"+r.ID+"/restore", "tok-admin-t2", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("restore t1 id via t2: %d", rec.Code)
	}
	if got, _ := e.store.GetAny(t.Context(), "t1", r.ID); got.State != registries.StateRemoved {
		t.Fatalf("rejected restores changed state: %+v", got)
	}
	if rec := e.do(http.MethodPost, registriesPath+"/nope/restore", "tok-admin", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("restore unknown: %d", rec.Code)
	}

	// A lapsed license does not block restore.
	e.ent.licensed = false
	rec := e.do(http.MethodPost, restore, "tok-admin-no-purge", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("restore: %d %s", rec.Code, rec.Body.String())
	}
	got := decodeRegistry(t, rec.Body.Bytes())
	if got.State != registries.StateActive || got.DeletedAt != nil || got.Slug != "npmjs" {
		t.Fatalf("restored = %+v", got)
	}
	if last := e.audit.events[len(e.audit.events)-1]; last.Action != audit.ActionRegistryRestore || !strings.Contains(last.Detail, "registry_id="+r.ID) {
		t.Fatalf("audit = %+v", last)
	}

	// Once restored it is listed and patchable again.
	if rec := e.do(http.MethodPatch, registriesPath+"/"+r.ID, "tok-admin", map[string]any{"display_name": "back"}); rec.Code != http.StatusOK {
		t.Fatalf("patch restored: %d", rec.Code)
	}
}

func TestRegistries_RestoreAfterRetention(t *testing.T) {
	e := newRegistryEnv(t)
	body := mirrorBody("short")
	body["retention_days"] = 1
	r := e.mustCreate(t, body)
	e.do(http.MethodDelete, registriesPath+"/"+r.ID, "tok-admin", nil)

	e.store.ageRemoval(r.ID, 25*time.Hour)
	rec := e.do(http.MethodPost, registriesPath+"/"+r.ID+"/restore", "tok-admin", nil)
	if rec.Code != http.StatusConflict || !strings.Contains(decodeErr(t, rec).Error.Message, "retention") {
		t.Fatalf("restore after retention: %d %s", rec.Code, rec.Body.String())
	}
	if got, _ := e.store.GetAny(t.Context(), "t1", r.ID); got.State != registries.StateRemoved {
		t.Fatalf("state = %s", got.State)
	}

	// Within the window it still works.
	e.store.ageRemoval(r.ID, 23*time.Hour)
	if rec := e.do(http.MethodPost, registriesPath+"/"+r.ID+"/restore", "tok-admin", nil); rec.Code != http.StatusOK {
		t.Fatalf("restore within retention: %d %s", rec.Code, rec.Body.String())
	}
}

// A mirror that holds cached content keeps its upstream: bytes fetched from
// one upstream would otherwise be served as the next one's.
func TestRegistries_UpstreamChangeNeedsAnEmptyCache(t *testing.T) {
	e := newRegistryEnv(t)
	r := e.mustCreate(t, mirrorBody("npmjs"))
	other := e.mustCreate(t, mirrorBody("other"))
	e.putContent(t, r.ID+"/npm/left-pad/left-pad-1.0.0.tgz", other.ID+"/keep")
	e.cache.prefixes[registries.StoragePrefix(r.ID)] = true
	path := registriesPath + "/" + r.ID
	repoint := map[string]any{"upstream_url": "https://93.184.216.40/"}

	rec := e.do(http.MethodPatch, path, "tok-admin", repoint)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "cache/purge") {
		t.Fatalf("repoint with cached content: %d %s", rec.Code, rec.Body.String())
	}
	if got, _ := e.store.GetAny(t.Context(), "t1", r.ID); got.UpstreamURL != r.UpstreamURL {
		t.Fatalf("a refused repoint changed the upstream to %q", got.UpstreamURL)
	}

	// Anything but a different upstream still goes through.
	for name, body := range map[string]map[string]any{
		"rename":     {"display_name": "renamed"},
		"same url":   {"upstream_url": r.UpstreamURL},
		"trailing /": {"upstream_url": strings.TrimRight(r.UpstreamURL, "/") + "/"},
		"retention":  {"retention_days": 30},
	} {
		if rec := e.do(http.MethodPatch, path, "tok-admin", body); rec.Code != http.StatusOK {
			t.Fatalf("%s with cached content: %d %s", name, rec.Code, rec.Body.String())
		}
	}

	// Purging the cache is its own permission, and removes only this mirror's content.
	purge := path + "/cache/purge"
	for _, tok := range []string{"tok-publisher", "tok-reader", "tok-admin-no-purge"} {
		if rec := e.do(http.MethodPost, purge, tok, nil); rec.Code != http.StatusForbidden {
			t.Fatalf("cache purge as %s: %d", tok, rec.Code)
		}
	}
	if rec := e.do(http.MethodPost, purge, "tok-admin-t2", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("cache purge via t2 on t1 path: %d", rec.Code)
	}
	if !e.hasContent(t, r.ID+"/npm/left-pad/left-pad-1.0.0.tgz") {
		t.Fatal("a refused cache purge deleted content")
	}
	rec = e.do(http.MethodPost, purge, "tok-purge-only", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"deleted_objects":1`) {
		t.Fatalf("cache purge: %d %s", rec.Code, rec.Body.String())
	}
	if e.hasContent(t, r.ID+"/npm/left-pad/left-pad-1.0.0.tgz") || !e.hasContent(t, other.ID+"/keep") {
		t.Fatal("cache purge did not delete exactly this mirror's content")
	}
	if !slices.Equal(e.cache.forgotten, []string{registries.StoragePrefix(r.ID)}) {
		t.Fatalf("catalog forgot %v", e.cache.forgotten)
	}
	if got, _ := e.store.GetAny(t.Context(), "t1", r.ID); got.State != registries.StateActive {
		t.Fatalf("cache purge changed the registry to %q", got.State)
	}
	last := e.audit.events[len(e.audit.events)-1]
	if last.Action != audit.ActionRegistryCachePurge || !strings.Contains(last.Detail, "deleted_objects=1") || last.Actor != "u-tok-purge-only" {
		t.Fatalf("audit = %+v", last)
	}

	// Now the upstream can change.
	if rec := e.do(http.MethodPatch, path, "tok-admin", repoint); rec.Code != http.StatusOK {
		t.Fatalf("repoint after cache purge: %d %s", rec.Code, rec.Body.String())
	}
}

func TestRegistries_CachePurgeRefusals(t *testing.T) {
	e := newRegistryEnv(t)
	hosted := e.mustCreate(t, map[string]any{"slug": "internal", "ecosystem": "npm", "kind": "hosted"})
	if rec := e.do(http.MethodPost, registriesPath+"/"+hosted.ID+"/cache/purge", "tok-admin", nil); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("cache purge of a hosted registry: %d %s", rec.Code, rec.Body.String())
	}

	r := e.mustCreate(t, mirrorBody("npmjs"))
	e.content = noPrefixStore{e.content}
	if rec := e.do(http.MethodPost, registriesPath+"/"+r.ID+"/cache/purge", "tok-admin", nil); rec.Code != http.StatusNotImplemented {
		t.Fatalf("cache purge on storage without prefix delete: %d %s", rec.Code, rec.Body.String())
	}
}

func TestRegistries_Purge(t *testing.T) {
	e := newRegistryEnv(t)
	r := e.mustCreate(t, mirrorBody("npmjs"))
	other := e.mustCreate(t, mirrorBody("other"))
	// reg-10 shares reg-1's id as a string prefix but not as a path prefix.
	e.putContent(t, r.ID+"/a/one", r.ID+"/b/two", other.ID+"/keep", r.ID+"0/lookalike")
	purge := registriesPath + "/" + r.ID + "/purge"

	// An active registry is never purged.
	if rec := e.do(http.MethodPost, purge, "tok-admin", nil); rec.Code != http.StatusConflict {
		t.Fatalf("purge active: %d %s", rec.Code, rec.Body.String())
	}
	if !e.hasContent(t, r.ID+"/a/one") {
		t.Fatal("purge of an active registry deleted content")
	}

	e.do(http.MethodDelete, registriesPath+"/"+r.ID, "tok-admin", nil)

	// registries:hard_delete is its own permission; tenant-scoped.
	for _, tok := range []string{"tok-publisher", "tok-reader", "tok-admin-no-purge"} {
		if rec := e.do(http.MethodPost, purge, tok, nil); rec.Code != http.StatusForbidden {
			t.Fatalf("purge as %s: %d", tok, rec.Code)
		}
	}
	if rec := e.do(http.MethodPost, purge, "tok-admin-t2", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("purge via t2 on t1 path: %d", rec.Code)
	}
	if rec := e.do(http.MethodPost, "/api/v1/tenants/t2/registries/"+r.ID+"/purge", "tok-admin-t2", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("purge t1 id via t2: %d", rec.Code)
	}
	if !e.hasContent(t, r.ID+"/a/one") {
		t.Fatal("rejected purges deleted content")
	}

	// A lapsed license does not block purge.
	e.ent.licensed = false
	rec := e.do(http.MethodPost, purge, "tok-purge-only", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("purge: %d %s", rec.Code, rec.Body.String())
	}
	got := decodeRegistry(t, rec.Body.Bytes())
	if got.State != registries.StatePurged || got.PurgedAt == nil || got.DeletedAt == nil {
		t.Fatalf("purged = %+v", got)
	}
	if e.hasContent(t, r.ID+"/a/one") || e.hasContent(t, r.ID+"/b/two") {
		t.Fatal("registry content survived purge")
	}
	if !e.hasContent(t, other.ID+"/keep") || !e.hasContent(t, r.ID+"0/lookalike") {
		t.Fatal("purge deleted another registry's content")
	}
	last := e.audit.events[len(e.audit.events)-1]
	if last.Action != audit.ActionRegistryPurge || !strings.Contains(last.Detail, "deleted_objects=2") || last.Actor != "u-tok-purge-only" {
		t.Fatalf("audit = %+v", last)
	}

	// The row and slug remain; it cannot come back or be re-removed.
	if rec := e.do(http.MethodPost, registriesPath+"/"+r.ID+"/restore", "tok-admin", nil); rec.Code != http.StatusConflict {
		t.Fatalf("restore purged: %d", rec.Code)
	}
	if rec := e.do(http.MethodPost, registriesPath, "tok-admin", mirrorBody("npmjs")); rec.Code != http.StatusConflict {
		t.Fatalf("recreate purged slug: %d", rec.Code)
	}
	rec = e.do(http.MethodGet, registriesPath+"?state=purged", "tok-admin", nil)
	var list struct {
		Data []registries.Registry `json:"data"`
	}
	if _ = json.Unmarshal(rec.Body.Bytes(), &list); len(list.Data) != 1 || list.Data[0].ID != r.ID {
		t.Fatalf("purged list: %s", rec.Body.String())
	}
	if rec := e.do(http.MethodDelete, registriesPath+"/"+r.ID, "tok-admin", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("delete purged: %d", rec.Code)
	}

	// Purging again repeats the content delete.
	e.putContent(t, r.ID+"/late")
	if rec := e.do(http.MethodPost, purge, "tok-admin", nil); rec.Code != http.StatusOK {
		t.Fatalf("second purge: %d %s", rec.Code, rec.Body.String())
	}
	if e.hasContent(t, r.ID+"/late") {
		t.Fatal("second purge left content")
	}
}

func TestRegistries_PurgeStorageProblems(t *testing.T) {
	setup := func(t *testing.T) (*registryEnv, registries.Registry) {
		e := newRegistryEnv(t)
		r := e.mustCreate(t, mirrorBody("npmjs"))
		e.do(http.MethodDelete, registriesPath+"/"+r.ID, "tok-admin", nil)
		return e, r
	}

	t.Run("storage without prefix delete is 501 and changes nothing", func(t *testing.T) {
		e, r := setup(t)
		e.content = noPrefixStore{memstore.New()}
		rec := e.do(http.MethodPost, registriesPath+"/"+r.ID+"/purge", "tok-admin", nil)
		if rec.Code != http.StatusNotImplemented || decodeErr(t, rec).Error.Code != CodeNotImplemented {
			t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
		}
		if got, _ := e.store.GetAny(t.Context(), "t1", r.ID); got.State != registries.StateRemoved {
			t.Fatalf("state = %s, want removed", got.State)
		}
	})
	t.Run("no content resolver configured is 501", func(t *testing.T) {
		e, r := setup(t)
		e.router = NewRouter(Deps{
			Tokens:             e.tokenStoreForStatic(),
			PermissionResolver: NewPermissionResolver(rbactest.NewStore(), nil),
			Registries:         e.store,

			RateLimitTokens: ratelimit.NewTokenBucket(), RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
			RateLimitDefaultRPS: 1000, RateLimitDefaultBurst: 1000, RateLimitDefaultConcurrency: 100,
		})
		rec := e.do(http.MethodPost, registriesPath+"/"+r.ID+"/purge", "tok-admin", nil)
		if rec.Code != http.StatusNotImplemented {
			t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
		}
	})
	t.Run("storage resolve failure is 500 and changes nothing", func(t *testing.T) {
		e, r := setup(t)
		e.contentErr = errors.New("bucket not configured")
		rec := e.do(http.MethodPost, registriesPath+"/"+r.ID+"/purge", "tok-admin", nil)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
		}
		if got, _ := e.store.GetAny(t.Context(), "t1", r.ID); got.State != registries.StateRemoved {
			t.Fatalf("state = %s, want removed", got.State)
		}
	})
	t.Run("failed delete can be retried", func(t *testing.T) {
		e, r := setup(t)
		mem := memstore.New()
		calls := 0
		e.content = failingPrefixStore{Store: mem, calls: &calls}
		rec := e.do(http.MethodPost, registriesPath+"/"+r.ID+"/purge", "tok-admin", nil)
		if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "s3 unavailable") {
			t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
		}
		// The registry is already purged, so it cannot be restored while
		// content may remain.
		if got, _ := e.store.GetAny(t.Context(), "t1", r.ID); got.State != registries.StatePurged {
			t.Fatalf("state = %s, want purged", got.State)
		} else if got.ContentDeletedAt != nil {
			t.Fatal("content_deleted_at is set although the delete failed")
		}
		if rec := e.do(http.MethodPost, registriesPath+"/"+r.ID+"/restore", "tok-admin", nil); rec.Code != http.StatusConflict {
			t.Fatalf("restore after failed purge: %d", rec.Code)
		}
		if _, err := mem.Put(context.Background(), r.ID+"/x", strings.NewReader("d")); err != nil {
			t.Fatal(err)
		}
		e.content = mem
		if rec := e.do(http.MethodPost, registriesPath+"/"+r.ID+"/purge", "tok-admin", nil); rec.Code != http.StatusOK {
			t.Fatalf("retry: %d %s", rec.Code, rec.Body.String())
		}
		if e.hasContent(t, r.ID+"/x") {
			t.Fatal("retry left content")
		}
		if got, _ := e.store.GetAny(t.Context(), "t1", r.ID); got.ContentDeletedAt == nil {
			t.Fatal("content_deleted_at is unset after the retry succeeded")
		}
	})
}
