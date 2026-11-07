// Package hostedparity is the shared delivery contract of the hosted
// registries, as a test: each ecosystem builds a Rig over its own router and
// Run checks that its stored files are served the same way as every other
// ecosystem's. It is test support, imported only from _test files.
package hostedparity

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	settingkeys "github.com/kurra-dev/kurra/internal/settings"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/usage/usagetest"
)

// Metered is one usage record: what was metered, under which ecosystem, and
// whether it was a redirect to storage (Bytes is then the file's size).
type Metered = usagetest.Metered

// Usage is a usage.Store that records every request and redirect.
type Usage = usagetest.Store

// Audit records the actions of the audit events a hosted.Default writes.
type Audit struct {
	mu      sync.Mutex
	actions []string
}

func (a *Audit) Record(_ context.Context, e audit.Event) error {
	a.mu.Lock()
	a.actions = append(a.actions, e.Action)
	a.mu.Unlock()
	return nil
}

// Count is how many events carried action.
func (a *Audit) Count(action string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	n := 0
	for _, got := range a.actions {
		if got == action {
			n++
		}
	}
	return n
}

type settings struct {
	mu sync.Mutex
	m  map[string]any
}

func (s *settings) EffectiveSettings(context.Context, string) (map[string]any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m, nil
}

type blocklist struct {
	mu      sync.Mutex
	verdict policy.Verdict
	err     error
}

func (b *blocklist) Check(context.Context, auth.Principal, registry.Artifact) (policy.Verdict, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.verdict, b.err
}

// Fixture is a Gateway's storage, settings and manual blocklist taken over by
// the test: a presigning store, a tenant settings map and a blocklist verdict.
type Fixture struct {
	Gateway *cache.Gateway
	Store   *storagetest.PresignStore
	// Usage and Audit are for the builder to wire into the handler: Usage as
	// its usage store, Audit through Governance (hosted.NewDefault).
	Usage *Usage
	Audit *Audit

	settings  *settings
	blocklist *blocklist
}

// Install replaces gw's storage with a presigning store and gives it a tenant
// settings map and a blocklist the test controls. Call it before seeding the
// registry, so the seeded files land in the presigning store.
func Install(gw *cache.Gateway) *Fixture {
	f := &Fixture{
		Gateway:   gw,
		Store:     storagetest.NewPresignStore(),
		Usage:     &Usage{},
		Audit:     &Audit{},
		settings:  &settings{m: map[string]any{}},
		blocklist: &blocklist{},
	}
	gw.Buckets = storagetest.Shared{Store: f.Store}
	gw.Settings = f.settings
	gw.Blocklist = f.blocklist
	return f
}

// Governance is a hosted.Governance that audits into f.Audit, meters into
// f.Usage and refuses a publish of a disabled ecosystem, as the default
// governance does in production.
func (f *Fixture) Governance() hosted.Governance {
	if f.Gateway == nil {
		return hosted.NewDefault(f.Audit, f.Usage, nil)
	}
	return hosted.NewDefault(f.Audit, f.Usage, map[hosted.Check]hosted.Checker{
		hosted.CheckEcosystem: hosted.EcosystemEnabled{Disabled: f.Gateway.EcosystemDisabled},
	})
}

// disableEcosystem switches eco off for the tenant, or every ecosystem back on
// when eco is empty, keeping the other settings.
func (f *Fixture) disableEcosystem(eco string) {
	f.settings.mu.Lock()
	defer f.settings.mu.Unlock()
	m := maps.Clone(f.settings.m)
	if eco == "" {
		delete(m, settingkeys.KeyDisabledEcosystems)
	} else {
		m[settingkeys.KeyDisabledEcosystems] = []any{eco}
	}
	f.settings.m = m
}

// Rig is one ecosystem's registry as Run drives it.
type Rig struct {
	*Fixture
	// Ecosystem is the registry's ecosystem: what a read is metered under.
	Ecosystem ecosystem.Ecosystem
	// Do sends a request to the registry.
	Do func(method, path string, header http.Header) *httptest.ResponseRecorder
	// Artifact is a route of the redirectable class. Body is exactly what it
	// serves and Key the storage key of that object.
	Artifact string
	Body     []byte
	Key      string
	// Metadata lists routes that always stream, with a body.
	Metadata []string
	// ProxyOnly marks an ecosystem that never redirects.
	ProxyOnly bool
	// HeadUnrouted marks an ecosystem whose router answers no HEAD for the
	// artifact; the case then checks only that it is no redirect.
	HeadUnrouted bool
	// ServesBlocked marks an ecosystem that serves a blocked package and
	// records the fact instead of refusing it: its signed index cannot be
	// edited, and refusing one file would abort a whole install. Flagged is
	// the number of such records.
	ServesBlocked bool
	Flagged       func() int

	// presignBase is how many presigns were made before the current case.
	presignBase int
}

// presigns are the URLs presigned since the current case began.
func (r *Rig) presigns() []storagetest.PresignCall { return r.Store.Presigns()[r.presignBase:] }

// Sender is a Rig.Do that sends each request to router under prefix, after
// auth has put the registry's credentials on it.
func Sender(router http.Handler, prefix string, auth func(*http.Request)) func(method, path string, header http.Header) *httptest.ResponseRecorder {
	return func(method, path string, header http.Header) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, prefix+path, nil)
		for k, vs := range header {
			req.Header[k] = vs
		}
		auth(req)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
}

// Bearer authenticates requests with a bearer token.
func Bearer(token string) func(*http.Request) {
	return func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+token) }
}

func (r *Rig) configure(mode string, minBytes int64) {
	r.settings.mu.Lock()
	r.settings.m = map[string]any{registries.SettingDeliveryMode: mode}
	r.settings.mu.Unlock()
	r.Gateway.Delivery.RedirectMinBytes = minBytes
}

// setSetting adds a tenant setting to those configure last wrote.
func (r *Rig) setSetting(key string, value any) {
	r.settings.mu.Lock()
	r.settings.m[key] = value
	r.settings.mu.Unlock()
}

// failBlocklist makes the blocklist unable to answer, or answer again.
func (r *Rig) failBlocklist(err error) {
	r.blocklist.mu.Lock()
	r.blocklist.err = err
	r.blocklist.mu.Unlock()
}

func (r *Rig) block() {
	r.blocklist.mu.Lock()
	r.blocklist.verdict = policy.Verdict{Decision: policy.Block, Reasons: []string{"flagged"}}
	r.blocklist.mu.Unlock()
}

func (r *Rig) noPresigns(t *testing.T, when string) {
	t.Helper()
	if calls := r.presigns(); len(calls) != 0 {
		t.Fatalf("%d URLs presigned %s: %v", len(calls), when, calls)
	}
}

func (r *Rig) expectStream(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), r.Body) {
		t.Fatalf("status = %d, %d byte body, want 200 with the %d bytes served", rec.Code, rec.Body.Len(), len(r.Body))
	}
	if loc := rec.Header().Get("Location"); loc != "" {
		t.Fatalf("a streamed answer carries Location %q", loc)
	}
	r.noPresigns(t, "for a streamed answer")
	r.expectMetered(t, Metered{Ecosystem: string(r.Ecosystem), Bytes: int64(len(r.Body))})
}

func (r *Rig) expectRedirect(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusTemporaryRedirect {
		t.Fatalf("status = %d, want 307 (body %q)", rec.Code, rec.Body.String())
	}
	if got, want := rec.Header().Get("Location"), storagetest.URLFor(r.Key); got != want {
		t.Fatalf("Location = %q, want %q", got, want)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("a redirect carried a %d byte body", rec.Body.Len())
	}
	if calls := r.presigns(); len(calls) != 1 || calls[0].Key != r.Key {
		t.Fatalf("presigns = %v, want exactly one for %s", calls, r.Key)
	}
	r.expectMetered(t, Metered{Ecosystem: string(r.Ecosystem), Bytes: int64(len(r.Body)), Redirected: true})
}

func (r *Rig) expectMetered(t *testing.T, want Metered) {
	t.Helper()
	if got := r.Usage.Calls(); len(got) != 1 || got[0] != want {
		t.Fatalf("usage = %+v, want exactly %+v", got, want)
	}
}

// expectUnmetered is for a request that moved no bytes.
func (r *Rig) expectUnmetered(t *testing.T, what string) {
	t.Helper()
	if got := r.Usage.Calls(); len(got) != 0 {
		t.Fatalf("usage = %+v after %s, want none", got, what)
	}
}

// Run checks the rig against the contract every hosted ecosystem shares: a
// 307 to the stored object in redirect mode, the bytes in proxy mode (with
// ranges), never a redirect for metadata, HEAD, a small file or a proxy-only
// ecosystem, and a governance refusal in both modes. Each case starts from a
// clean store of presigns and usage, which Run resets.
func Run(t *testing.T, rig *Rig) {
	t.Helper()
	get := func(path string) *httptest.ResponseRecorder { return rig.Do(http.MethodGet, path, nil) }
	size := int64(len(rig.Body))
	if size < 4 {
		t.Fatalf("the artifact is %d bytes; the cases need at least 4", size)
	}
	reset := func() {
		rig.Usage.Reset()
		rig.presignBase = len(rig.Store.Presigns())
	}

	t.Run("redirect_mode", func(t *testing.T) {
		reset()
		// A file exactly the minimum size still redirects.
		rig.configure(registries.DeliveryRedirect, size)
		rec := get(rig.Artifact)
		if rig.ProxyOnly {
			rig.expectStream(t, rec)
			return
		}
		rig.expectRedirect(t, rec)
	})

	t.Run("proxy_mode", func(t *testing.T) {
		reset()
		rig.configure(registries.DeliveryProxy, 1)
		rig.expectStream(t, get(rig.Artifact))
	})

	t.Run("small_file_streams", func(t *testing.T) {
		reset()
		rig.configure(registries.DeliveryRedirect, size+1)
		rig.expectStream(t, get(rig.Artifact))
	})

	t.Run("range_in_proxy_mode", func(t *testing.T) {
		reset()
		rig.configure(registries.DeliveryProxy, 1)
		rec := rig.Do(http.MethodGet, rig.Artifact, http.Header{"Range": {"bytes=1-3"}})
		if rec.Code != http.StatusPartialContent || !bytes.Equal(rec.Body.Bytes(), rig.Body[1:4]) {
			t.Fatalf("status = %d, body %q, want 206 with %q", rec.Code, rec.Body.Bytes(), rig.Body[1:4])
		}
		if got, want := rec.Header().Get("Content-Range"), "bytes 1-3/"+strconv.FormatInt(size, 10); got != want {
			t.Fatalf("Content-Range = %q, want %q", got, want)
		}
		rig.noPresigns(t, "for a range request in proxy mode")
	})

	t.Run("metadata_and_head_never_redirect", func(t *testing.T) {
		for _, mode := range []string{registries.DeliveryProxy, registries.DeliveryRedirect} {
			reset()
			rig.configure(mode, 1)
			for _, path := range rig.Metadata {
				rec := get(path)
				if rec.Code != http.StatusOK || rec.Header().Get("Location") != "" || rec.Body.Len() == 0 {
					t.Fatalf("%s mode: GET %s = %d, Location %q, %d byte body, want a streamed 200",
						mode, path, rec.Code, rec.Header().Get("Location"), rec.Body.Len())
				}
			}
			rig.Usage.Reset()
			rec := rig.Do(http.MethodHead, rig.Artifact, nil)
			if rig.HeadUnrouted {
				if rec.Code == http.StatusTemporaryRedirect || rec.Header().Get("Location") != "" || rec.Body.Len() != 0 && rec.Code == http.StatusOK {
					t.Fatalf("%s mode: HEAD = %d, Location %q, %d byte body, want no redirect", mode, rec.Code, rec.Header().Get("Location"), rec.Body.Len())
				}
				continue
			}
			if rec.Code != http.StatusOK || rec.Header().Get("Location") != "" || rec.Body.Len() != 0 {
				t.Fatalf("%s mode: HEAD = %d, Location %q, %d byte body, want a 200 with no body",
					mode, rec.Code, rec.Header().Get("Location"), rec.Body.Len())
			}
			if got := rec.Header().Get("Content-Length"); got != strconv.FormatInt(size, 10) {
				t.Fatalf("%s mode: HEAD Content-Length = %q, want %d", mode, got, size)
			}
			rig.expectUnmetered(t, "a HEAD")
		}
		rig.noPresigns(t, "for metadata and HEAD")
	})

	// A tenant that switched the ecosystem off is refused every read, the
	// registry's documents as well as its files.
	t.Run("disabled_ecosystem", func(t *testing.T) {
		reset()
		rig.configure(registries.DeliveryRedirect, 1)
		rig.setSetting(settingkeys.KeyDisabledEcosystems, []any{string(rig.Ecosystem)})
		refused := func(method, path string) {
			if rec := rig.Do(method, path, nil); rec.Code != http.StatusForbidden {
				t.Errorf("%s %s = %d, want 403 (body %q)", method, path, rec.Code, rec.Body.String())
			}
		}
		for _, path := range append([]string{rig.Artifact}, rig.Metadata...) {
			refused(http.MethodGet, path)
		}
		if !rig.HeadUnrouted {
			refused(http.MethodHead, rig.Artifact)
		}
		rig.noPresigns(t, "for a disabled ecosystem")
		rig.expectUnmetered(t, "a refusal")
	})

	t.Run("blocked_file", func(t *testing.T) {
		rig.block()
		defer func() {
			rig.blocklist.mu.Lock()
			rig.blocklist.verdict = policy.Verdict{}
			rig.blocklist.mu.Unlock()
		}()
		flaggedBefore := 0
		if rig.Flagged != nil {
			flaggedBefore = rig.Flagged()
		}
		for _, mode := range []string{registries.DeliveryProxy, registries.DeliveryRedirect} {
			reset()
			rig.configure(mode, 1)
			rec := get(rig.Artifact)
			if rig.ServesBlocked {
				// Served as it would be unblocked, and recorded.
				if rec.Code == http.StatusUnavailableForLegalReasons {
					t.Fatalf("%s mode: a blocked package was refused with 451; this ecosystem serves and flags it", mode)
				}
				want := http.StatusOK
				if mode == registries.DeliveryRedirect && !rig.ProxyOnly {
					want = http.StatusTemporaryRedirect
				}
				if rec.Code != want {
					t.Fatalf("%s mode: status = %d, want %d", mode, rec.Code, want)
				}
				continue
			}
			if rec.Code != http.StatusUnavailableForLegalReasons {
				t.Fatalf("%s mode: status = %d, want 451 (body %q)", mode, rec.Code, rec.Body.String())
			}
			if loc := rec.Header().Get("Location"); loc != "" {
				t.Fatalf("%s mode: a blocked file was redirected to %q", mode, loc)
			}
			rig.expectUnmetered(t, "a refusal")
		}
		if rig.ServesBlocked {
			// The record is repeated at most once an interval per package, so
			// only that the serving was recorded at all is checked.
			if rig.Flagged != nil && rig.Flagged() <= flaggedBefore {
				t.Fatal("serving a blocked package was not recorded")
			}
		} else {
			rig.noPresigns(t, "for a blocked file")
		}
	})

	// A blocklist that cannot answer refuses the read for a tenant that asked
	// for that, with a 503 to retry, and is otherwise ignored.
	t.Run("blocklist_unavailable", func(t *testing.T) {
		rig.failBlocklist(errors.New("governance store down"))
		defer rig.failBlocklist(nil)
		served := func(t *testing.T, mode string, rec *httptest.ResponseRecorder) {
			t.Helper()
			if mode == registries.DeliveryRedirect && !rig.ProxyOnly {
				rig.expectRedirect(t, rec)
				return
			}
			rig.expectStream(t, rec)
		}
		for _, mode := range []string{registries.DeliveryProxy, registries.DeliveryRedirect} {
			reset()
			rig.configure(mode, 1)
			served(t, mode, get(rig.Artifact))

			reset()
			rig.configure(mode, 1)
			rig.setSetting(cache.GovernanceFailClosedKey, true)
			rec := get(rig.Artifact)
			if rig.ServesBlocked {
				// The package's own policy flags rather than refuses.
				served(t, mode, rec)
				continue
			}
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("%s mode: status = %d, want 503 (body %q)", mode, rec.Code, rec.Body.String())
			}
			if rec.Header().Get("Retry-After") == "" {
				t.Fatalf("%s mode: a 503 for an unavailable check carries no Retry-After", mode)
			}
			if loc := rec.Header().Get("Location"); loc != "" {
				t.Fatalf("%s mode: an unchecked file was redirected to %q", mode, loc)
			}
			rig.noPresigns(t, "for a file whose policy could not be checked")
			rig.expectUnmetered(t, "a refusal")
		}
	})
}
