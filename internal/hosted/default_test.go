package hosted

import (
	"context"
	"errors"
	"testing"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

type recordingAudit struct {
	events []audit.Event
	err    error
}

func (r *recordingAudit) Record(_ context.Context, e audit.Event) error {
	r.events = append(r.events, e)
	return r.err
}

type usageCall struct {
	tenant, ecosystem string
	bytes             int64
	hit               bool
}

type recordingUsage struct {
	calls []usageCall
	err   error
}

func (r *recordingUsage) RecordRequest(_ context.Context, tenantID, ecosystem string, bytes int64, hit bool) error {
	r.calls = append(r.calls, usageCall{tenantID, ecosystem, bytes, hit})
	return r.err
}

type fakeChecker struct {
	allowed bool
	reason  string
	err     error
	calls   int
}

func (f *fakeChecker) Check(context.Context, Request) (bool, string, error) {
	f.calls++
	return f.allowed, f.reason, f.err
}

var hostedReg = registries.Registry{
	ID: "reg-1", TenantID: "tenant-a", Ecosystem: ecosystem.NPM, Kind: registries.KindHosted, Slug: "internal",
}

func TestReport_AuditAndUsage(t *testing.T) {
	tests := []struct {
		name       string
		ev         Event
		wantAction string
		wantUsage  []usageCall
		wantMeta   map[string]any
	}{
		{
			"publish",
			Event{Kind: EventPublish, Registry: hostedReg, Actor: "u1", OrganizationID: "org-a", Name: "@acme/x", Version: "1.0.0", Bytes: 500},
			audit.ActionHostedPublish,
			[]usageCall{{"tenant-a", "npm", 0, false}},
			map[string]any{"registry_id": "reg-1", "name": "@acme/x", "version": "1.0.0"},
		},
		{
			"delete",
			Event{Kind: EventDelete, Registry: hostedReg, Actor: "u1", Name: "@acme/x", Version: "1.0.0"},
			audit.ActionHostedDelete, nil, map[string]any{"name": "@acme/x"},
		},
		{
			"read is metered, not audited",
			Event{Kind: EventRead, Registry: hostedReg, Name: "@acme/x", Version: "1.0.0", Bytes: 1234},
			"", []usageCall{{"tenant-a", "npm", 1234, true}}, nil,
		},
		{
			"change uses the given action and records the outcome",
			Event{Kind: EventChange, Registry: hostedReg, Actor: "u1", Name: "@acme/x", Version: "1.0.0", Action: audit.ActionHostedDistTag, Outcome: OutcomeSuccess, Metadata: map[string]any{"tag": "beta"}},
			audit.ActionHostedDistTag, nil, map[string]any{"name": "@acme/x", "version": "1.0.0", "outcome": "success", "tag": "beta"},
		},
		{
			"a refused attempt is audited under the refused action, even without a name",
			Event{Kind: EventRefused, Registry: hostedReg, Actor: "u1", Outcome: OutcomeUnsupported, Metadata: map[string]any{"operation": "owner"}},
			audit.ActionHostedRefused, nil, map[string]any{"registry_id": "reg-1", "outcome": "unsupported", "operation": "owner"},
		},
		{
			"registry change uses the given action",
			Event{Kind: EventRegistryChange, Registry: hostedReg, Actor: "u1", Action: audit.ActionRegistryRestore, Metadata: map[string]any{"reason": "test"}},
			audit.ActionRegistryRestore, nil, map[string]any{"registry_slug": "internal", "ecosystem": "npm", "kind": "hosted", "reason": "test"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a, u := &recordingAudit{}, &recordingUsage{}
			if err := NewDefault(a, u, nil).Report(context.Background(), tt.ev); err != nil {
				t.Fatalf("Report: %v", err)
			}
			if len(u.calls) != len(tt.wantUsage) || (len(u.calls) == 1 && u.calls[0] != tt.wantUsage[0]) {
				t.Errorf("usage = %+v, want %+v", u.calls, tt.wantUsage)
			}
			if tt.wantAction == "" {
				if len(a.events) != 0 {
					t.Errorf("unexpected audit events: %+v", a.events)
				}
				return
			}
			if len(a.events) != 1 {
				t.Fatalf("audit events = %+v", a.events)
			}
			e := a.events[0]
			if e.Action != tt.wantAction || e.TenantID != "tenant-a" || e.Actor != tt.ev.Actor || e.OrganizationID != tt.ev.OrganizationID {
				t.Errorf("audit event = %+v", e)
			}
			if e.Detail != "" {
				t.Errorf("detail = %q, want empty", e.Detail)
			}
			for k, want := range tt.wantMeta {
				if e.Metadata[k] != want {
					t.Errorf("metadata[%q] = %v, want %v (all: %v)", k, e.Metadata[k], want, e.Metadata)
				}
			}
		})
	}
}

func TestReport_Errors(t *testing.T) {
	d := NewDefault(&recordingAudit{}, &recordingUsage{}, nil)
	mirror := hostedReg
	mirror.Kind = registries.KindMirror

	for _, tc := range []struct {
		name string
		ev   Event
		want error
	}{
		{"mirror registry", Event{Kind: EventPublish, Registry: mirror, Name: "x"}, ErrNotHosted},
		{"unknown kind", Event{Kind: "bogus", Registry: hostedReg}, ErrInvalidEvent},
		{"publish without a name", Event{Kind: EventPublish, Registry: hostedReg}, ErrInvalidEvent},
		{"registry change without an action", Event{Kind: EventRegistryChange, Registry: hostedReg}, ErrInvalidEvent},
		{"change without an action", Event{Kind: EventChange, Registry: hostedReg, Name: "x"}, ErrInvalidEvent},
	} {
		if err := d.Report(context.Background(), tc.ev); !errors.Is(err, tc.want) {
			t.Errorf("%s: err = %v, want %v", tc.name, err, tc.want)
		}
	}
}

func TestReport_SinkFailures(t *testing.T) {
	// A failed audit write is returned; a failed meter write is not, and
	// does not stop the audit record.
	ev := Event{Kind: EventPublish, Registry: hostedReg, Name: "x", Version: "1"}
	a := &recordingAudit{err: errors.New("audit down")}
	if err := NewDefault(a, &recordingUsage{}, nil).Report(context.Background(), ev); err == nil {
		t.Fatal("audit failure was swallowed")
	}
	a = &recordingAudit{}
	if err := NewDefault(a, &recordingUsage{err: errors.New("usage down")}, nil).Report(context.Background(), ev); err != nil || len(a.events) != 1 {
		t.Fatalf("usage failure: err=%v events=%d", err, len(a.events))
	}
	// Nil sinks are skipped.
	if err := NewDefault(nil, nil, nil).Report(context.Background(), ev); err != nil {
		t.Fatalf("nil sinks: %v", err)
	}
}

func TestDecide(t *testing.T) {
	ctx := context.Background()
	req := func(checks ...Check) Request {
		return Request{Registry: hostedReg, Operation: OpPublish, Name: "x", Version: "1", Checks: checks}
	}

	t.Run("no checks requested allows", func(t *testing.T) {
		dec, err := NewDefault(nil, nil, nil).Decide(ctx, req())
		if err != nil || !dec.Allowed || len(dec.Skipped) != 0 {
			t.Fatalf("Decide = %+v, %v", dec, err)
		}
	})
	t.Run("a check with no checker is skipped and reported", func(t *testing.T) {
		dec, err := NewDefault(nil, nil, nil).Decide(ctx, req(CheckScan, CheckLicense))
		if err != nil || !dec.Allowed || len(dec.Skipped) != 2 || dec.Skipped[0] != CheckScan {
			t.Fatalf("Decide = %+v, %v", dec, err)
		}
	})
	t.Run("only opted-in checks run, in order, first refusal wins", func(t *testing.T) {
		scan := &fakeChecker{allowed: true}
		lic := &fakeChecker{allowed: false, reason: "GPL-3.0 is not allowed"}
		quota := &fakeChecker{allowed: true}
		d := NewDefault(nil, nil, map[Check]Checker{CheckScan: scan, CheckLicense: lic, CheckQuota: quota})
		dec, err := d.Decide(ctx, req(CheckScan, CheckLicense, CheckQuota))
		if err != nil || dec.Allowed || dec.Check != CheckLicense || dec.Reason != "GPL-3.0 is not allowed" {
			t.Fatalf("Decide = %+v, %v", dec, err)
		}
		if scan.calls != 1 || lic.calls != 1 || quota.calls != 0 {
			t.Errorf("calls scan=%d license=%d quota=%d", scan.calls, lic.calls, quota.calls)
		}
		// A registered checker that is not requested does not run.
		if dec, _ := d.Decide(ctx, req(CheckScan)); !dec.Allowed || lic.calls != 1 {
			t.Errorf("unrequested checker ran or decision wrong: %+v", dec)
		}
	})
	t.Run("a failing check fails closed", func(t *testing.T) {
		d := NewDefault(nil, nil, map[Check]Checker{CheckScan: &fakeChecker{err: errors.New("scanner down")}})
		dec, err := d.Decide(ctx, req(CheckScan))
		if err == nil || dec.Allowed {
			t.Fatalf("Decide = %+v, %v", dec, err)
		}
	})
	t.Run("the checkers map is copied", func(t *testing.T) {
		checkers := map[Check]Checker{CheckScan: &fakeChecker{allowed: true}}
		d := NewDefault(nil, nil, checkers)
		checkers[CheckLicense] = &fakeChecker{reason: "added later"}
		delete(checkers, CheckScan)
		dec, err := d.Decide(ctx, req(CheckScan, CheckLicense))
		if err != nil || !dec.Allowed || len(dec.Skipped) != 1 || dec.Skipped[0] != CheckLicense {
			t.Fatalf("Decide = %+v, %v; the caller's later edits leaked in", dec, err)
		}
	})
	t.Run("delete is accepted", func(t *testing.T) {
		del := req()
		del.Operation = OpDelete
		if dec, err := NewDefault(nil, nil, nil).Decide(ctx, del); err != nil || !dec.Allowed {
			t.Fatalf("Decide = %+v, %v", dec, err)
		}
	})
	t.Run("mirrors and unknown operations are refused", func(t *testing.T) {
		mirror := hostedReg
		mirror.Kind = registries.KindMirror
		if _, err := NewDefault(nil, nil, nil).Decide(ctx, Request{Registry: mirror, Operation: OpPublish}); !errors.Is(err, ErrNotHosted) {
			t.Errorf("mirror: %v", err)
		}
		if _, err := NewDefault(nil, nil, nil).Decide(ctx, Request{Registry: hostedReg, Operation: "read"}); !errors.Is(err, ErrInvalidEvent) {
			t.Errorf("operation: %v", err)
		}
	})
}
