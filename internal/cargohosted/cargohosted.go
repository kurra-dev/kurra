// Package cargohosted serves the Cargo registries of kind hosted: kurra is the
// origin for the crates published to them, and a miss is a 404, never a fetch
// from index.crates.io. See kurra's docs/cargo/README.md. Handler satisfies
// api.CargoHosted.
package cargohosted

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/cargopackage"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
	"github.com/kurra-dev/kurra/internal/usage"
)

// cargoPublishedEcosystem is the ecosystem name published crates carry in the
// catalog and usage records, distinct from the mirror's "cargo".
const cargoPublishedEcosystem = "cargo-published"

// Handler serves hosted Cargo registries from a Store, a Gateway (for .crate
// storage) and Usage (for metering).
type Handler struct {
	Store   cargopackage.Store
	Gateway *cache.Gateway
	// Usage meters crate downloads when Governance is nil.
	Usage usage.Store
	// Governance audits every write, including refused attempts, and meters
	// downloads. Nil skips auditing.
	Governance hosted.Governance
	// Reservations holds each registry's reserved names, which strict mode
	// checks a publish against. Required: publishing is refused without it,
	// because a missing store must not read as "nothing is reserved".
	Reservations reservations.Store
	// EverHosted records every crate published, which feeds the tenant's
	// mirror deny list (the reservations.Denier also drops its cached
	// decisions). nil skips recording.
	EverHosted EverHostedRecorder
	// MirrorDenier lets a publish warn about a dependency on crates.io that
	// the tenant's mirrors refuse. nil skips the warning.
	MirrorDenier MirrorDenier
	// Guardrail refuses publishing a name a mirror of the tenant already
	// serves. nil skips it.
	Guardrail *reservations.Guardrail
	// MaxPublishBytes caps an uploaded .crate; 0 means
	// config.DefaultCargoMaxPublishBytes.
	MaxPublishBytes int64

	// listing holds each crate revision's versions for the index's
	// governance marks.
	listing api.HostedListingVersions
}

func (e *Handler) maxCrateBytes() int64 {
	if e.MaxPublishBytes > 0 {
		return e.MaxPublishBytes
	}
	return config.DefaultCargoMaxPublishBytes
}

var _ api.CargoHosted = (*Handler)(nil)

// Operations of the write routes, as the audit lines name them.
const (
	opPublish = "publish"
	opYank    = "yank"
	opUnyank  = "unyank"
	opOwners  = "owners"
)

// cargoError writes an error in Cargo's own registry-API envelope
// (`{"errors":[{"detail":"..."}]}`): cargo parses errors[].detail to show the
// user a real message rather than a raw HTTP status.
func cargoError(c *gin.Context, status int, detail string) {
	c.JSON(status, gin.H{"errors": []gin.H{{"detail": detail}}})
}

// lookupFailed answers a store error with a 502 and never falls back to a
// mirror.
func lookupFailed(c *gin.Context, what string, err error) {
	slog.WarnContext(c.Request.Context(), "cargo hosted lookup failed", "what", what, "err", err)
	cargoError(c, http.StatusBadGateway, "lookup failed")
}

func principalActor(p auth.Principal) string {
	return p.Actor()
}

// Governed reports whether the handler was built with a Governance.
func (e *Handler) Governed() bool { return e.Governance != nil }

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
		slog.WarnContext(ctx, "cargo hosted audit record failed", "kind", string(ev.Kind), "name", ev.Name, "err", err)
	}
}

// meterRead meters a download through the governance seam, or the usage
// recorder when there is none, under the registry's ecosystem. bytes are the
// bytes streamed, or the crate's size when the download was redirected to
// storage. A request that served no bytes (HEAD, 304) is not a download.
func (e *Handler) meterRead(c *gin.Context, reg registries.Registry, name, version string, bytes int64, redirected bool) {
	if bytes <= 0 {
		return
	}
	ctx := c.Request.Context()
	if e.Governance != nil {
		e.report(ctx, reg, api.PrincipalFrom(c), hosted.Event{Kind: hosted.EventRead, Name: name, Version: version, Bytes: bytes, Redirected: redirected})
		return
	}
	hosted.MeterRead(ctx, e.Usage, reg, bytes, redirected)
}

// writeCall is one write request: it answers in Cargo's error shape and
// audits every refusal, so no attempt goes unrecorded.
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
	cargoError(w.c, status, message)
	w.h.report(w.c.Request.Context(), w.reg, w.principal, hosted.Event{
		Kind:    hosted.EventRefused,
		Name:    w.name,
		Version: w.version,
		Outcome: outcome,
		Detail:  "operation=" + strconv.Quote(w.op) + " status=" + strconv.Itoa(status) + " reason=" + strconv.Quote(message),
	})
}

// requirePermission answers 403, audited, unless the token holds perm.
func (w *writeCall) requirePermission(perm rbac.Permission) bool {
	if api.HasPermission(w.principal, perm) {
		return true
	}
	w.fail(http.StatusForbidden, hosted.OutcomeRefused, "this token lacks the "+string(perm)+" permission")
	return false
}
