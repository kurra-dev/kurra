// Package rubygemshosted serves the RubyGems registries of kind hosted: kurra
// is the origin for the gems pushed to them, and a miss is a 404, never a
// fetch from rubygems.org. Handler satisfies api.RubyGemsHosted. See
// docs/rubygems/README.md.
//
// A hosted registry serves Bundler: the compact index (versions, info/<gem>,
// names) and .gem downloads. The legacy Marshal indexes `gem install --source`
// reads are not served.
package rubygemshosted

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
	"github.com/kurra-dev/kurra/internal/rubygemspackage"
	"github.com/kurra-dev/kurra/internal/usage"
)

// rubygemsPublishedEcosystem is the ecosystem name pushed gems carry in the
// catalog and usage records, distinct from the mirror's "rubygems".
const rubygemsPublishedEcosystem = "rubygems-published"

// Handler serves hosted RubyGems registries from a Store, a Gateway (for .gem
// storage) and Usage (for metering).
type Handler struct {
	Store   rubygemspackage.Store
	Gateway *cache.Gateway
	// Usage meters gem downloads when Governance is nil.
	Usage usage.Store
	// Governance audits every write, including refused attempts, and meters
	// downloads. Nil skips auditing.
	Governance hosted.Governance
	// Entitlement gates push behind entitlement.FeatureHostedRegistry. Reads
	// and yank are never gated, so a lapsed organization keeps serving and can
	// still take a version out of service. Required: a nil Entitlement is a
	// caller bug, not "unlicensed."
	Entitlement entitlement.Checker
	// Reservations holds each registry's reserved names, which strict mode
	// checks a push against. Required: pushing is refused without it, because
	// a missing store must not read as "nothing is reserved".
	Reservations reservations.Store
	// EverHosted records every gem pushed, which feeds the tenant's mirror
	// deny list (the reservations.Denier also drops its cached decisions).
	// nil skips recording.
	EverHosted EverHostedRecorder
	// Guardrail refuses pushing a name a mirror of the tenant already
	// serves. nil skips it.
	Guardrail *reservations.Guardrail
	// MaxPushBytes caps a pushed .gem; 0 means config.DefaultRubyGemsMaxPushBytes.
	MaxPushBytes int64
}

func (e *Handler) maxGemBytes() int64 {
	if e.MaxPushBytes > 0 {
		return e.MaxPushBytes
	}
	return config.DefaultRubyGemsMaxPushBytes
}

var _ api.RubyGemsHosted = (*Handler)(nil)

// Operations of the write routes, as the audit lines name them.
const (
	opPush   = "push"
	opYank   = "yank"
	opOwners = "owners"
	opAPIKey = "api_key"
)

// requireHostedLicensed answers 403 (plain text, which `gem` prints) unless
// the organization holds the hosted-registry entitlement. Called only for
// pushes: reads and yank stay available to a lapsed organization.
func (e *Handler) requireHostedLicensed(w *writeCall) bool {
	orgID := w.principal.OrganizationID
	licensed, err := e.Entitlement.HasFeature(w.c.Request.Context(), orgID, entitlement.FeatureHostedRegistry)
	if err != nil {
		w.fail(http.StatusInternalServerError, hosted.OutcomeFailed, fmt.Sprintf("entitlement lookup failed: %v", err))
		return false
	}
	if !licensed {
		w.fail(http.StatusForbidden, hosted.OutcomeRefused, "hosted RubyGems publishing is not licensed for this organization")
		return false
	}
	return true
}

// lookupFailed answers a store error with a 502 and never falls back to a
// mirror.
func lookupFailed(c *gin.Context, what string, err error) {
	slog.WarnContext(c.Request.Context(), "rubygems hosted lookup failed", "what", what, "err", err)
	c.String(http.StatusBadGateway, "lookup failed")
}

func principalActor(p auth.Principal) string {
	if p.UserID != "" {
		return p.UserID
	}
	if p.TokenID != "" {
		return "token:" + p.TokenID
	}
	return ""
}

// report records ev through the governance seam. An audit failure is logged:
// it cannot undo the write that already happened.
func (e *Handler) report(ctx context.Context, reg registries.Registry, p auth.Principal, ev hosted.Event) {
	if e.Governance == nil {
		return
	}
	ev.Registry = reg
	ev.Actor = principalActor(p)
	ev.OrganizationID = p.OrganizationID
	if err := e.Governance.Report(context.WithoutCancel(ctx), ev); err != nil {
		slog.WarnContext(ctx, "rubygems hosted audit record failed", "kind", string(ev.Kind), "name", ev.Name, "err", err)
	}
}

// meterRead meters a download through the governance seam, or the usage
// recorder when there is none. A request that served no bytes (HEAD, 304) is
// not a download.
func (e *Handler) meterRead(c *gin.Context, reg registries.Registry, name, version string, bytes int64) {
	if bytes <= 0 {
		return
	}
	ctx := c.Request.Context()
	if e.Governance != nil {
		e.report(ctx, reg, api.PrincipalFrom(c), hosted.Event{Kind: hosted.EventRead, Name: name, Version: version, Bytes: bytes})
		return
	}
	if e.Usage == nil {
		return
	}
	if err := e.Usage.RecordRequest(ctx, reg.TenantID, rubygemsPublishedEcosystem, bytes, true); err != nil {
		slog.WarnContext(ctx, "usage record failed", "err", err)
	}
}

// writeCall is one write request: it answers in plain text, which `gem`
// prints, and audits every refusal, so no attempt goes unrecorded.
type writeCall struct {
	h         *Handler
	c         *gin.Context
	reg       registries.Registry
	principal auth.Principal
	op        string
	name      string
	version   string
}

func (e *Handler) newWrite(c *gin.Context, op, name, version string) *writeCall {
	return &writeCall{h: e, c: c, reg: api.RegistryFrom(c), principal: api.PrincipalFrom(c), op: op, name: name, version: version}
}

// fail answers with the error and audits the attempt as having changed
// nothing.
func (w *writeCall) fail(status int, outcome, message string) {
	w.c.String(status, message)
	w.h.report(w.c.Request.Context(), w.reg, w.principal, hosted.Event{
		Kind:    hosted.EventRefused,
		Name:    w.name,
		Version: w.version,
		Outcome: outcome,
		Detail:  "operation=" + strconv.Quote(w.op) + " status=" + strconv.Itoa(status) + " reason=" + strconv.Quote(message),
	})
}

// requirePublishPermission answers 403 unless the token may publish: yank,
// owner changes and key requests change a registry's content or access like a
// push does.
func (w *writeCall) requirePublishPermission() bool {
	if api.HasPermission(w.principal, rbac.PermissionRubyGemsPublish) {
		return true
	}
	w.fail(http.StatusForbidden, hosted.OutcomeRefused, "this token lacks the "+string(rbac.PermissionRubyGemsPublish)+" permission")
	return false
}
