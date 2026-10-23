package hosted

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"strconv"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/usage"
)

// ErrNotHosted is returned for a registry that is not a hosted registry.
var ErrNotHosted = errors.New("hosted: registry is not a hosted registry")

// ErrInvalidEvent is returned for an event or request that is missing what
// its kind needs.
var ErrInvalidEvent = errors.New("hosted: invalid event")

// AuditRecorder is the audit log's write side (*audit.Logger).
type AuditRecorder interface {
	Record(ctx context.Context, e audit.Event) error
}

// Default is the Governance every ecosystem gets: it audits through the
// audit log, meters through the usage recorder and runs whichever Checkers
// were registered. Either sink may be nil to skip it.
type Default struct {
	audit    AuditRecorder
	usage    usage.Recorder
	checkers map[Check]Checker
}

// NewDefault returns the default Governance. checkers maps a check to the
// Checker that evaluates it; checks with no entry are skipped. The map is
// copied, so the caller may keep using its own. A Default holds no per-request
// state, so one is shared by every ecosystem.
func NewDefault(a AuditRecorder, u usage.Recorder, checkers map[Check]Checker) *Default {
	return &Default{audit: a, usage: u, checkers: maps.Clone(checkers)}
}

// Decide runs the checks req asks for, in order, and stops at the first
// refusal. A check nobody registered a Checker for is skipped and listed in
// Decision.Skipped. It accepts OpPublish and OpDelete, though no delete path
// calls it, and fails with ErrNotHosted for a registry that is not hosted.
func (d *Default) Decide(ctx context.Context, req Request) (Decision, error) {
	if req.Registry.Kind != registries.KindHosted {
		return Decision{}, ErrNotHosted
	}
	if req.Operation != OpPublish && req.Operation != OpDelete {
		return Decision{}, fmt.Errorf("%w: operation %q", ErrInvalidEvent, req.Operation)
	}
	dec := Decision{Allowed: true}
	for _, check := range req.Checks {
		c, ok := d.checkers[check]
		if !ok {
			dec.Skipped = append(dec.Skipped, check)
			continue
		}
		allowed, reason, err := c.Check(ctx, req)
		if err != nil {
			return Decision{}, fmt.Errorf("hosted: %s check: %w", check, err)
		}
		if !allowed {
			return Decision{Check: check, Reason: reason, Skipped: dec.Skipped}, nil
		}
	}
	return dec, nil
}

func (d *Default) Report(ctx context.Context, ev Event) error {
	r := ev.Registry
	if r.Kind != registries.KindHosted {
		return ErrNotHosted
	}
	var action string
	switch ev.Kind {
	case EventPublish:
		action = audit.ActionHostedPublish
	case EventDelete:
		action = audit.ActionHostedDelete
	case EventRegistryChange:
		if ev.Action == "" {
			return fmt.Errorf("%w: registry change without an audit action", ErrInvalidEvent)
		}
		action = ev.Action
	case EventChange:
		if ev.Action == "" {
			return fmt.Errorf("%w: change without an audit action", ErrInvalidEvent)
		}
		action = ev.Action
	case EventRefused:
		action = ev.Action
		if action == "" {
			action = audit.ActionHostedRefused
		}
	case EventRead:
	default:
		return fmt.Errorf("%w: kind %q", ErrInvalidEvent, ev.Kind)
	}
	if (ev.Kind == EventPublish || ev.Kind == EventDelete) && ev.Name == "" {
		return fmt.Errorf("%w: %s without a name", ErrInvalidEvent, ev.Kind)
	}

	switch ev.Kind {
	case EventPublish:
		d.meter(ctx, r, 0, false, false)
	case EventRead:
		d.meter(ctx, r, ev.Bytes, true, ev.Redirected)
	}
	if action == "" || d.audit == nil {
		return nil
	}

	detail := "registry_id=" + r.ID + " slug=" + strconv.Quote(r.Slug) + " ecosystem=" + string(r.Ecosystem) + " kind=" + string(r.Kind)
	artifact := ""
	if ev.Name != "" {
		detail += " name=" + strconv.Quote(ev.Name)
		artifact = string(r.Ecosystem) + "/" + r.Slug + "/" + ev.Name
		if ev.Version != "" {
			detail += " version=" + strconv.Quote(ev.Version)
			artifact += "@" + ev.Version
		}
	}
	if ev.Outcome != "" {
		detail += " outcome=" + ev.Outcome
	}
	if ev.Detail != "" {
		detail += " " + ev.Detail
	}
	return d.audit.Record(ctx, audit.Event{
		Actor: ev.Actor, Action: action, Artifact: artifact, Detail: detail,
		TenantID: r.TenantID, OrganizationID: ev.OrganizationID,
	})
}

func (d *Default) meter(ctx context.Context, r registries.Registry, bytes int64, hit, redirected bool) {
	record(ctx, d.usage, r, bytes, hit, redirected)
}

// MeterRead records a hosted download on u: bytes streamed, or the object's
// size when the download was redirected to storage. Every hosted registry
// meters under its own ecosystem, as mirrors do. A nil u records nothing.
func MeterRead(ctx context.Context, u usage.Recorder, r registries.Registry, bytes int64, redirected bool) {
	record(ctx, u, r, bytes, true, redirected)
}

func record(ctx context.Context, u usage.Recorder, r registries.Registry, bytes int64, hit, redirected bool) {
	if u == nil {
		return
	}
	var err error
	rr, canRedirect := u.(usage.RedirectRecorder)
	switch {
	case redirected && canRedirect:
		err = rr.RecordRedirect(ctx, r.TenantID, string(r.Ecosystem), bytes, hit)
	case redirected:
		err = u.RecordRequest(ctx, r.TenantID, string(r.Ecosystem), 0, hit)
	default:
		err = u.RecordRequest(ctx, r.TenantID, string(r.Ecosystem), bytes, hit)
	}
	if err != nil {
		slog.WarnContext(ctx, "usage record failed", "err", err)
	}
}

var _ Governance = (*Default)(nil)
