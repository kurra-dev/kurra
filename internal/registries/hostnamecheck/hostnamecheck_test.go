package hostnamecheck

import (
	"context"
	"errors"
	"maps"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/registries"
)

type recordedCheck struct {
	hostname string
	passed   bool
	grace    time.Duration
}

// fakeSource lists a fixed set of names and answers each check from results.
type fakeSource struct {
	mu      sync.Mutex
	names   []registries.VerifiedHostname
	results map[string]registries.HostnameCheckResult
	listErr error
	recErr  error
	checks  []recordedCheck
}

func (f *fakeSource) ListVerifiedHostnames(_ context.Context, limit int) ([]registries.VerifiedHostname, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	if len(f.names) > limit {
		return f.names[:limit], nil
	}
	return f.names, nil
}

func (f *fakeSource) RecordHostnameCheck(_ context.Context, hostname string, passed bool, _ time.Time, grace time.Duration) (registries.HostnameCheckResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.checks = append(f.checks, recordedCheck{hostname, passed, grace})
	if f.recErr != nil {
		return registries.HostnameCheckResult{}, f.recErr
	}
	return f.results[hostname], nil
}

// fakeVerifier answers per hostname: nil passes.
type fakeVerifier map[string]error

func (v fakeVerifier) Verify(_ context.Context, _, hostname, _ string) error { return v[hostname] }

type recordingInvalidator struct {
	mu   sync.Mutex
	regs []registries.Registry
}

func (r *recordingInvalidator) Invalidate(reg registries.Registry) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.regs = append(r.regs, reg)
}

type recordingAuditor struct {
	mu     sync.Mutex
	events []audit.Event
}

func (r *recordingAuditor) Record(_ context.Context, e audit.Event) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, e)
	return nil
}

func name(host string) registries.VerifiedHostname {
	return registries.VerifiedHostname{Hostname: host, RegistryID: "reg-" + host, TenantID: "t1", Platform: "hub.registry.example.com"}
}

var errUnverified = &registries.VerifyError{Hostname: "x", Target: "y", Reason: "the name has no CNAME record"}

func TestRunRecordsEachOutcome(t *testing.T) {
	reg := registries.Registry{ID: "reg-1", TenantID: "t1"}
	src := &fakeSource{
		names: []registries.VerifiedHostname{name("ok.acme.com"), name("new.acme.com"), name("old.acme.com"), name("lapsed.acme.com"), name("gone.acme.com")},
		results: map[string]registries.HostnameCheckResult{
			"ok.acme.com":     {Outcome: registries.HostnameCheckPassed, Registry: reg},
			"new.acme.com":    {Outcome: registries.HostnameCheckFailing, NewlyFailing: true, Registry: reg},
			"old.acme.com":    {Outcome: registries.HostnameCheckFailing, Registry: reg},
			"lapsed.acme.com": {Outcome: registries.HostnameCheckReleased, Registry: reg, Primary: true},
			"gone.acme.com":   {Outcome: registries.HostnameCheckGone},
		},
	}
	inv, aud := &recordingInvalidator{}, &recordingAuditor{}
	job := &Job{
		Source: src, Invalidator: inv, Auditor: aud, Grace: 3 * time.Hour,
		Verifier: fakeVerifier{"new.acme.com": errUnverified, "old.acme.com": errUnverified, "lapsed.acme.com": errUnverified},
	}

	res, err := job.Run(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if res != (Result{Checked: 5, Passed: 1, Failing: 2, Released: 1, Gone: 1}) {
		t.Errorf("result = %+v", res)
	}
	for _, c := range src.checks {
		if c.grace != 3*time.Hour {
			t.Errorf("%s was recorded with grace %v", c.hostname, c.grace)
		}
		if want := c.hostname == "ok.acme.com" || c.hostname == "gone.acme.com"; c.passed != want {
			t.Errorf("%s recorded passed=%v", c.hostname, c.passed)
		}
	}

	// Only the first failure and the release are audited, and only a release
	// drops cached resolutions.
	var actions []string
	for _, e := range aud.events {
		actions = append(actions, e.Action)
		if e.Actor != Actor || e.TenantID != "t1" {
			t.Errorf("event = %+v", e)
		}
	}
	if len(actions) != 2 {
		t.Fatalf("audit actions = %v, want the first failure and the release", actions)
	}
	if len(inv.regs) != 1 {
		t.Errorf("invalidated %d registries, want 1", len(inv.regs))
	}
	for _, e := range aud.events {
		want := map[string]any{"registry_id": "reg-1", "hostname": "lapsed.acme.com", "reason": "verification_lapsed", "was_primary": true}
		if e.Action == audit.ActionRegistryHostnameRelease && !maps.Equal(e.Metadata, want) {
			t.Errorf("release metadata = %v", e.Metadata)
		}
	}
}

// A check that could not be made says nothing about the name, so it is not
// recorded and cannot advance a grace period.
func TestRunDoesNotRecordAnUncompletedCheck(t *testing.T) {
	src := &fakeSource{names: []registries.VerifiedHostname{name("a.acme.com")}}
	job := &Job{Source: src, Verifier: fakeVerifier{"a.acme.com": &registries.RateLimitedError{Wait: time.Second}}}

	res, err := job.Run(t.Context())
	if err != nil || res.Errors != 1 || len(src.checks) != 0 {
		t.Errorf("result = %+v, %v, recorded %v", res, err, src.checks)
	}
}

func TestRunCountsAFailedRecordAndGoesOn(t *testing.T) {
	src := &fakeSource{names: []registries.VerifiedHostname{name("a.acme.com"), name("b.acme.com")}, recErr: errors.New("db down")}
	res, err := (&Job{Source: src, Verifier: fakeVerifier{}}).Run(t.Context())
	if err != nil || res.Errors != 2 || len(src.checks) != 2 {
		t.Errorf("result = %+v, %v, recorded %v", res, err, src.checks)
	}
}

func TestRunFailsWhenTheListCannotBeRead(t *testing.T) {
	boom := errors.New("db down")
	if _, err := (&Job{Source: &fakeSource{listErr: boom}, Verifier: fakeVerifier{}}).Run(t.Context()); !errors.Is(err, boom) {
		t.Errorf("err = %v", err)
	}
}

func TestRunHonoursTheBatchSizeAndDefaultGrace(t *testing.T) {
	src := &fakeSource{names: []registries.VerifiedHostname{name("a.acme.com"), name("b.acme.com"), name("c.acme.com")}}
	res, err := (&Job{Source: src, Verifier: fakeVerifier{}, BatchSize: 2, Concurrency: 1}).Run(t.Context())
	if err != nil || res.Checked != 2 {
		t.Fatalf("result = %+v, %v", res, err)
	}
	if src.checks[0].grace != DefaultGrace {
		t.Errorf("grace = %v, want the default %v", src.checks[0].grace, DefaultGrace)
	}
}

func TestRunStopsWhenTheContextEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	src := &fakeSource{names: []registries.VerifiedHostname{name("a.acme.com")}}
	if _, err := (&Job{Source: src, Verifier: fakeVerifier{}}).Run(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
}
