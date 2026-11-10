package hostedparity

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/registries"
)

// RecordingGovernance is a hosted.Governance that keeps every Decide request
// and every Report event, in call order, and answers Decide as told. Report
// goes on to the governance it wraps, if any, so audit and usage still land
// in a Fixture. Its answer starts as "allow".
type RecordingGovernance struct {
	inner hosted.Governance

	mu      sync.Mutex
	canned  bool
	answer  hosted.Decision
	failure error
	log     []recorded
}

// recorded is one call: a Decide request or a Report event.
type recorded struct {
	request *hosted.Request
	event   *hosted.Event
}

// NewRecordingGovernance wraps inner, which may be nil. With a nil inner, an
// allowing Decide answers Allowed and Report records only.
func NewRecordingGovernance(inner hosted.Governance) *RecordingGovernance {
	return &RecordingGovernance{inner: inner}
}

// Allow makes Decide answer as the wrapped governance does, or Allowed when
// there is none.
func (g *RecordingGovernance) Allow() { g.set(false, hosted.Decision{}, nil) }

// Refuse makes Decide refuse with check and reason.
func (g *RecordingGovernance) Refuse(check hosted.Check, reason string) {
	g.set(true, hosted.Decision{Check: check, Reason: reason}, nil)
}

// Fail makes Decide return err.
func (g *RecordingGovernance) Fail(err error) { g.set(true, hosted.Decision{}, err) }

// Answer makes Decide return d and err as they are.
func (g *RecordingGovernance) Answer(d hosted.Decision, err error) { g.set(true, d, err) }

func (g *RecordingGovernance) set(canned bool, d hosted.Decision, err error) {
	g.mu.Lock()
	g.canned, g.answer, g.failure = canned, d, err
	g.mu.Unlock()
}

// Reset forgets the calls so far; the answer stays.
func (g *RecordingGovernance) Reset() {
	g.mu.Lock()
	g.log = nil
	g.mu.Unlock()
}

// Requests are the Decide requests so far.
func (g *RecordingGovernance) Requests() []hosted.Request {
	g.mu.Lock()
	defer g.mu.Unlock()
	var out []hosted.Request
	for _, c := range g.log {
		if c.request != nil {
			out = append(out, *c.request)
		}
	}
	return out
}

// Events are the Report events so far, of kind when kind is not empty.
func (g *RecordingGovernance) Events(kind hosted.EventKind) []hosted.Event {
	g.mu.Lock()
	defer g.mu.Unlock()
	var out []hosted.Event
	for _, c := range g.log {
		if c.event != nil && (kind == "" || c.event.Kind == kind) {
			out = append(out, *c.event)
		}
	}
	return out
}

// DecidedBeforeReport reports whether a Decide call was made before the first
// Report of kind.
func (g *RecordingGovernance) DecidedBeforeReport(kind hosted.EventKind) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	decided := false
	for _, c := range g.log {
		if c.request != nil {
			decided = true
		}
		if c.event != nil && c.event.Kind == kind {
			return decided
		}
	}
	return false
}

func (g *RecordingGovernance) Decide(ctx context.Context, req hosted.Request) (hosted.Decision, error) {
	g.mu.Lock()
	g.log = append(g.log, recorded{request: &req})
	canned, answer, failure := g.canned, g.answer, g.failure
	g.mu.Unlock()
	switch {
	case canned:
		return answer, failure
	case g.inner != nil:
		return g.inner.Decide(ctx, req)
	}
	return hosted.Decision{Allowed: true}, nil
}

func (g *RecordingGovernance) Report(ctx context.Context, ev hosted.Event) error {
	g.mu.Lock()
	g.log = append(g.log, recorded{event: &ev})
	g.mu.Unlock()
	if g.inner == nil {
		return nil
	}
	return g.inner.Report(ctx, ev)
}

var _ hosted.Governance = (*RecordingGovernance)(nil)

// PublishWant is what governance must have been asked about one accepted
// publish request.
type PublishWant struct {
	Name    string
	Version string
	// Size is the content size, 0 when the ecosystem cannot know it.
	Size int64
	// File and Digest are checked when not empty.
	File   string
	Digest string
	// NoPublishEvent marks a request that does not end in one EventPublish
	// (Maven reports each file as a change), so the request is not compared
	// with one.
	NoPublishEvent bool
}

// PublishResult is the answer to one publish request and what it should have
// asked governance.
type PublishResult struct {
	Rec  *httptest.ResponseRecorder
	Want PublishWant
}

// PublishRig is one ecosystem's hosted registry as RunPublish drives its
// publish path.
type PublishRig struct {
	*Fixture
	// Ecosystem is the registry's ecosystem.
	Ecosystem ecosystem.Ecosystem
	// Gov is the governance the handler under test was built with.
	Gov *RecordingGovernance
	// Publish sends one publish request that is valid and accepted when
	// governance allows it. It is called with n = 0, 1, 2, ...: each n must
	// name a version the registry has not seen and carry content no earlier
	// n did, so a refused call leaves nothing a later one collides with.
	Publish func(t *testing.T, n int) PublishResult
	// Prepare sends what a publish of version n needs before the request
	// governance decides on, when a registry protocol uploads it separately
	// (the blobs a manifest names, say). It runs before every Publish(n) with
	// governance allowing, and what governance saw is forgotten, so it may be
	// called again for an n it already prepared. Nil when one request is the
	// whole publish.
	Prepare func(t *testing.T, n int)
	// SetGovernance replaces the handler's governance; nil g means none. The
	// "no governance" case is skipped when this is nil.
	SetGovernance func(g hosted.Governance)
	// Stored counts what the registry's package store holds, when the blob
	// store alone cannot tell (nothing is stored by a refused request). Nil
	// compares the blob store only.
	Stored func() int
	// RefusalStatus is the status of a refused publish; 403 when zero.
	RefusalStatus int
	// UnavailableOutcome is the audit outcome of a publish that could not be
	// decided; OutcomeFailed when empty.
	UnavailableOutcome string
}

var sha256Hex = regexp.MustCompile(`^[0-9a-f]{64}$`)

// state is what a refused request must leave unchanged.
type state struct {
	blobs, stored, usage, refused, published int
}

func (r *PublishRig) snapshot() state {
	s := state{
		blobs:     r.Store.Len(),
		usage:     len(r.Usage.Calls()),
		refused:   r.Audit.Count(audit.ActionHostedRefused),
		published: r.Audit.Count(audit.ActionHostedPublish),
	}
	if r.Stored != nil {
		s.stored = r.Stored()
	}
	return s
}

// RunPublish checks the rig against the contract every hosted ecosystem's
// publish path shares: governance is asked exactly once per accepted publish
// request, before the version is claimed, and its answer is honoured. A
// refusal is the ecosystem's refusal status with the check named, audited as
// refused, and stores nothing; a decision that could not be made is a 503
// with Retry-After that never shows the error, audited as failed, and stores
// nothing; and either leaves nothing behind that stops the same publish
// succeeding afterwards. A missing governance and a check that was skipped
// let the publish through.
func RunPublish(t *testing.T, rig *PublishRig) {
	t.Helper()
	if rig.Publish == nil || rig.Gov == nil || rig.Fixture == nil {
		t.Fatal("a PublishRig needs a Fixture, a Gov and a Publish")
	}
	refusal := rig.RefusalStatus
	if refusal == 0 {
		refusal = http.StatusForbidden
	}
	unavailable := rig.UnavailableOutcome
	if unavailable == "" {
		unavailable = hosted.OutcomeFailed
	}
	accepted := func(t *testing.T, res PublishResult) {
		t.Helper()
		if res.Rec.Code < 200 || res.Rec.Code > 299 {
			t.Fatalf("publish status = %d, want 2xx (body %q)", res.Rec.Code, res.Rec.Body.String())
		}
	}
	unchanged := func(t *testing.T, before state, what string) {
		t.Helper()
		after := rig.snapshot()
		if after.blobs != before.blobs || after.stored != before.stored {
			t.Errorf("%s stored something: blobs %d -> %d, packages %d -> %d", what, before.blobs, after.blobs, before.stored, after.stored)
		}
		if after.usage != before.usage || after.published != before.published {
			t.Errorf("%s was metered or audited as a publish: usage %d -> %d, publish events %d -> %d", what, before.usage, after.usage, before.published, after.published)
		}
		if got, want := after.refused, before.refused+1; got != want {
			t.Errorf("%s: refused audit events = %d, want %d", what, got, want)
		}
	}
	oneRefusedEvent := func(t *testing.T, outcome, mention string) {
		t.Helper()
		if n := len(rig.Gov.Events(hosted.EventPublish)); n != 0 {
			t.Errorf("%d publish events were reported for a publish that did not happen", n)
		}
		events := rig.Gov.Events(hosted.EventRefused)
		if len(events) != 1 {
			t.Fatalf("refused events = %+v, want exactly one", events)
		}
		meta, err := json.Marshal(events[0].Metadata)
		if err != nil {
			t.Fatalf("marshal refused event metadata: %v", err)
		}
		if events[0].Outcome != outcome || !strings.Contains(string(meta), mention) {
			t.Errorf("refused event = outcome %q, metadata %s; want outcome %q mentioning %q", events[0].Outcome, meta, outcome, mention)
		}
	}
	oneDecide := func(t *testing.T, res PublishResult) hosted.Request {
		t.Helper()
		reqs := rig.Gov.Requests()
		if len(reqs) != 1 {
			t.Fatalf("Decide calls = %d, want exactly one per publish request", len(reqs))
		}
		checkRequest(t, rig, reqs[0], res.Want)
		return reqs[0]
	}
	// reset makes governance allow and forget everything, after sending what
	// the publish of version n needs before the request governance decides on.
	reset := func(t *testing.T, n int) {
		t.Helper()
		rig.Gov.Allow()
		if rig.Prepare != nil {
			rig.Prepare(t, n)
		}
		rig.Gov.Reset()
	}

	t.Run("allowed", func(t *testing.T) {
		reset(t, 0)
		before := rig.snapshot()
		res := rig.Publish(t, 0)
		accepted(t, res)
		req := oneDecide(t, res)
		if !rig.Gov.DecidedBeforeReport(hosted.EventPublish) && !res.Want.NoPublishEvent {
			t.Error("the publish event was reported before governance was asked")
		}
		if !res.Want.NoPublishEvent {
			events := rig.Gov.Events(hosted.EventPublish)
			if len(events) != 1 {
				t.Fatalf("publish events = %+v, want exactly one", events)
			}
			ev := events[0]
			if ev.Name != req.Name || ev.Version != req.Version || ev.Bytes != req.Size || ev.Actor != req.Actor ||
				ev.OrganizationID != req.OrganizationID || ev.Registry.ID != req.Registry.ID {
				t.Errorf("publish event %+v does not match the request %+v", ev, req)
			}
		}
		after := rig.snapshot()
		if after.blobs <= before.blobs && (rig.Stored == nil || after.stored <= before.stored) {
			t.Errorf("an accepted publish stored nothing: blobs %d -> %d", before.blobs, after.blobs)
		}
	})

	t.Run("refused", func(t *testing.T) {
		reset(t, 1)
		rig.Gov.Refuse(hosted.CheckTyposquat, "blocked by test policy")
		before := rig.snapshot()
		res := rig.Publish(t, 1)
		if res.Rec.Code != refusal {
			t.Fatalf("status = %d, want %d (body %q)", res.Rec.Code, refusal, res.Rec.Body.String())
		}
		if body := res.Rec.Body.String(); !strings.Contains(body, "typosquat") || !strings.Contains(body, "blocked by test policy") {
			t.Errorf("body %q names neither the check nor the reason", body)
		}
		oneDecide(t, res)
		oneRefusedEvent(t, hosted.OutcomeRefused, "typosquat")
		unchanged(t, before, "a refused publish")

		// Nothing was claimed: the same publish goes through once allowed.
		reset(t, 1)
		accepted(t, rig.Publish(t, 1))
	})

	t.Run("unavailable", func(t *testing.T) {
		reset(t, 2)
		rig.Gov.Fail(errors.New("checker exploded: secret-detail"))
		before := rig.snapshot()
		res := rig.Publish(t, 2)
		if res.Rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, want 503 (body %q)", res.Rec.Code, res.Rec.Body.String())
		}
		if res.Rec.Header().Get("Retry-After") == "" {
			t.Error("a 503 for an undecided publish carries no Retry-After")
		}
		if body := res.Rec.Body.String(); strings.Contains(body, "secret-detail") || strings.Contains(body, "exploded") {
			t.Errorf("body %q echoes the checker's error", body)
		}
		oneDecide(t, res)
		oneRefusedEvent(t, unavailable, "")
		unchanged(t, before, "an undecided publish")

		reset(t, 2)
		accepted(t, rig.Publish(t, 2))
	})

	t.Run("skipped_check_proceeds", func(t *testing.T) {
		reset(t, 3)
		rig.Gov.Answer(hosted.Decision{Allowed: true, Skipped: []hosted.Check{hosted.CheckScan}}, nil)
		defer rig.Gov.Allow()
		res := rig.Publish(t, 3)
		accepted(t, res)
		oneDecide(t, res)
	})

	t.Run("no_governance_proceeds", func(t *testing.T) {
		if rig.SetGovernance == nil {
			t.Skip("the rig cannot clear the handler's governance")
		}
		reset(t, 4)
		rig.SetGovernance(nil)
		defer rig.SetGovernance(rig.Gov)
		accepted(t, rig.Publish(t, 4))
		if n := len(rig.Gov.Requests()); n != 0 {
			t.Errorf("Decide calls = %d with no governance wired", n)
		}
	})

	// A tenant that switched the ecosystem off is refused a publish by the
	// governance's own check, not only by a canned answer. Last, since a rig
	// may give a version past the others the content of one already published.
	t.Run("disabled_ecosystem", func(t *testing.T) {
		if rig.settings == nil {
			t.Skip("the rig's fixture was not made by Install, so it holds no tenant settings")
		}
		reset(t, 5)
		rig.disableEcosystem(string(rig.Ecosystem))
		defer rig.disableEcosystem("")
		before := rig.snapshot()
		res := rig.Publish(t, 5)
		if res.Rec.Code != refusal {
			t.Fatalf("status = %d, want %d (body %q)", res.Rec.Code, refusal, res.Rec.Body.String())
		}
		if body := res.Rec.Body.String(); !strings.Contains(body, "ecosystem is disabled") {
			t.Errorf("body %q does not say the ecosystem is disabled", body)
		}
		req := oneDecide(t, res)
		if !slices.Contains(req.Checks, hosted.CheckEcosystem) {
			t.Errorf("checks = %v, want the ecosystem check asked for", req.Checks)
		}
		oneRefusedEvent(t, hosted.OutcomeRefused, "ecosystem")
		unchanged(t, before, "a publish of a disabled ecosystem")
	})
}

// checkRequest requires req to be the request want describes.
func checkRequest(t *testing.T, rig *PublishRig, req hosted.Request, want PublishWant) {
	t.Helper()
	if req.Operation != hosted.OpPublish {
		t.Errorf("operation = %q, want %q", req.Operation, hosted.OpPublish)
	}
	if req.Registry.Kind != registries.KindHosted || req.Registry.Ecosystem != rig.Ecosystem || req.Registry.ID == "" {
		t.Errorf("registry = %+v, want a hosted %s registry", req.Registry, rig.Ecosystem)
	}
	if req.Name != want.Name || req.Version != want.Version || req.Size != want.Size {
		t.Errorf("request names %q %q (%d bytes), want %q %q (%d bytes)", req.Name, req.Version, req.Size, want.Name, want.Version, want.Size)
	}
	if req.Actor == "" || req.OrganizationID == "" {
		t.Errorf("request has no identity: actor %q, organization %q", req.Actor, req.OrganizationID)
	}
	if want.File != "" && req.File != want.File {
		t.Errorf("file = %q, want %q", req.File, want.File)
	}
	if want.Digest != "" && req.Digest != want.Digest {
		t.Errorf("digest = %q, want %q", req.Digest, want.Digest)
	}
	if req.Digest != "" && !sha256Hex.MatchString(req.Digest) {
		t.Errorf("digest %q is not a hex sha256", req.Digest)
	}
}
