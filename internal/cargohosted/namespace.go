package cargohosted

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
)

// EverHostedRecorder is the ever-hosted record's write side
// (*reservations.Denier, which also drops its cached deny decisions).
type EverHostedRecorder interface {
	RecordPublish(ctx context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name, registryID string) (reservations.EverHosted, error)
}

// MirrorDenier answers whether the tenant's mirrors refuse a name
// (*reservations.Denier).
type MirrorDenier interface {
	MirrorDenied(ctx context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name string, addressing registries.Addressing) (reservations.Denial, error)
}

// everHostedRetries and everHostedRetryDelay bound how hard a publish tries
// to record its name before giving up and leaving it to the next publish.
var (
	everHostedRetries    = 3
	everHostedRetryDelay = 100 * time.Millisecond
)

// FindHostedName implements reservations.HostedNameFinder for Cargo.
func (e *Handler) FindHostedName(ctx context.Context, scope reservations.NameScope, tenantID string, globs []string, excludeRegistryID string) (reservations.HostedName, bool, error) {
	return e.Store.FindHostedName(ctx, scope, tenantID, globs, excludeRegistryID)
}

var (
	_ reservations.PurgeChecker     = (*Handler)(nil)
	_ reservations.HostedNameFinder = (*Handler)(nil)
)

// checkReserved applies strict mode: with it on (the default) a crate name no
// reservation of the registry covers is refused with 403, in Cargo's error
// shape, which cargo prints. It reports whether the publish may continue.
func (w *writeCall) checkReserved(name string) bool {
	e := w.h
	if e.Reservations == nil {
		w.fail(http.StatusInternalServerError, hosted.OutcomeFailed, "reservations are not configured")
		return false
	}
	dec, err := reservations.CheckPublish(w.c.Request.Context(), e.Reservations, w.reg, name)
	if err != nil {
		slog.ErrorContext(w.c.Request.Context(), "cargo publish: reservation lookup failed", "name", name, "registry_id", w.reg.ID, "err", err)
		w.fail(http.StatusInternalServerError, hosted.OutcomeFailed, "reservation lookup failed")
		return false
	}
	if dec.Allowed {
		return true
	}
	w.fail(http.StatusForbidden, hosted.OutcomeRefused,
		"no reservation of this registry covers the crate "+strconv.Quote(name)+", and the registry is in strict mode: "+
			"a user with the "+string(rbac.PermissionRegistriesAdmin)+" permission must reserve the name on the registry, or turn strict mode off. Nothing was published.")
	return false
}

// checkGuardrail refuses a publish of a name a mirror of the tenant already
// serves (409, naming the mirror and the override needed) and audits the
// warnings of a publish it lets through. It reports whether the publish may
// continue.
func (w *writeCall) checkGuardrail(name string) bool {
	e := w.h
	if e.Guardrail == nil {
		return true
	}
	ctx := w.c.Request.Context()
	verdict, err := e.Guardrail.CheckName(ctx, w.principal.OrganizationID, w.reg.TenantID, registries.Cargo, name)
	if err != nil {
		slog.ErrorContext(ctx, "cargo publish: public name check failed", "name", name, "registry_id", w.reg.ID, "err", err)
		w.fail(http.StatusInternalServerError, hosted.OutcomeFailed, "public name check failed")
		return false
	}
	if verdict.Refused {
		w.fail(http.StatusConflict, hosted.OutcomeConflict, verdict.Reason+". Nothing was published.")
		return false
	}
	for _, warn := range verdict.Warnings {
		e.report(ctx, w.reg, w.principal, hosted.Event{
			Kind: hosted.EventChange, Action: api.GuardrailAuditAction(warn.Kind), Name: name, Outcome: hosted.OutcomeSuccess,
			Detail: "operation=publish message=" + strconv.Quote(warn.Message) + " mirrors=" + strconv.Quote(strings.Join(warn.MirrorRegistryIDs, ",")),
		})
	}
	return true
}

// checkGovernance asks the registry's governance whether the publish may go
// on: a refusal is a 403 naming the check, and a decision that could not be
// made is a 503 to retry, whose cause is only logged. It reports whether the
// publish may continue.
func (w *writeCall) checkGovernance(name, version string, size int64, digest string) bool {
	ctx := w.c.Request.Context()
	outcome, dec, _ := hosted.Review(ctx, w.h.Governance, hosted.Request{
		Registry: w.reg, Operation: hosted.OpPublish, Name: name, Version: version, Size: size, Digest: digest,
		Actor: principalActor(w.principal), OrganizationID: w.principal.OrganizationID,
		Checks: hosted.ChecksFor(w.reg, hosted.OpPublish),
	})
	switch outcome {
	case hosted.Refused:
		w.fail(http.StatusForbidden, hosted.OutcomeRefused, hosted.RefusalMessage(dec)+". Nothing was published.")
		return false
	case hosted.Unavailable:
		w.c.Header("Retry-After", cargoPublishRetryAfter)
		w.fail(http.StatusServiceUnavailable, hosted.OutcomeFailed, "publish checks are unavailable; retry shortly. Nothing was published.")
		return false
	}
	return true
}

// recordEverHosted records the published crate name in the tenant's
// ever-hosted record, which makes the tenant's mirrors refuse it. It runs
// after the version is ready, not inside its claim: the record is another
// store, and a failed publish must not leave a name behind. Recording is
// idempotent, so it is retried here and repeated by every later publish of the
// name; if it still fails the publish stands (the crate is already served) and
// the failure is logged and audited.
func (w *writeCall) recordEverHosted(name string) {
	e := w.h
	if e.EverHosted == nil {
		return
	}
	ctx := context.WithoutCancel(w.c.Request.Context())
	var err error
	for attempt := range everHostedRetries {
		if attempt > 0 {
			time.Sleep(everHostedRetryDelay)
		}
		if _, err = e.EverHosted.RecordPublish(ctx, w.reg.TenantID, registries.Cargo, name, w.reg.ID); err == nil {
			return
		}
		if errors.Is(err, reservations.ErrNotFound) || errors.Is(err, reservations.ErrInvalidName) {
			break
		}
	}
	slog.ErrorContext(ctx, "cargo publish: recording the name in the ever-hosted record failed", "name", name, "registry_id", w.reg.ID, "err", err)
	e.report(ctx, w.reg, w.principal, hosted.Event{
		Kind: hosted.EventChange, Action: audit.ActionEverHostedRecordFailed, Name: name,
		Outcome: hosted.OutcomeFailed, Detail: "operation=publish ever_hosted=unrecorded err=" + strconv.Quote(err.Error()),
	})
}

// cratesIOIndexes are the index URLs cargo writes into a dependency's
// "registry" field for a dependency from crates.io: the git index's URL, which
// cargo uses for crates.io under either protocol, and the sparse index's.
var cratesIOIndexes = []string{
	"https://github.com/rust-lang/crates.io-index",
	"sparse+https://index.crates.io",
}

func isCratesIO(index string) bool {
	index = strings.TrimSuffix(strings.TrimSuffix(strings.TrimSpace(index), "/"), ".git")
	return slices.Contains(cratesIOIndexes, index)
}

// shadowedDependencyWarnings lists, for the publish metadata's dependencies
// on crates.io, those whose name the tenant's mirrors refuse because a hosted
// registry reserves or has hosted it: a build resolving that dependency
// through kurra's crates.io mirror would not get the public crate. It only
// warns; the publish goes ahead.
func (e *Handler) shadowedDependencyWarnings(ctx context.Context, reg registries.Registry, raw map[string]any) []string {
	deps, _ := raw["deps"].([]any)
	if e.MirrorDenier == nil || len(deps) == 0 {
		return []string{}
	}
	warnings := []string{}
	seen := map[string]bool{}
	for _, d := range deps {
		dep, _ := d.(map[string]any)
		index, _ := dep["registry"].(string)
		name, _ := dep["name"].(string)
		if name == "" || !isCratesIO(index) || seen[name] {
			continue
		}
		seen[name] = true
		den, err := e.MirrorDenier.MirrorDenied(ctx, reg.TenantID, registries.Cargo, name, registries.AddressingPath)
		if err != nil {
			slog.WarnContext(ctx, "cargo publish: dependency name check failed", "dependency", name, "registry_id", reg.ID, "err", err)
			continue
		}
		if den.Denied {
			warnings = append(warnings, fmt.Sprintf("the dependency %q is taken from crates.io, but a hosted registry of this organisation reserves or hosts a crate of that name, "+
				"so this tenant's crates.io mirror refuses it and a build that resolves it through kurra will not get the public crate", name))
		}
	}
	return warnings
}
