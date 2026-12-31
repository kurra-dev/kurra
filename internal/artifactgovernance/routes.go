package artifactgovernance

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/blockindex"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

type setOverrideRequest struct {
	Ecosystem string `json:"ecosystem"`
	// Hosted names the package published to one of the tenant's hosted
	// registries rather than the mirrors' package of that name.
	Hosted   bool   `json:"hosted,omitempty"`
	Name     string `json:"name"`
	Version  string `json:"version,omitempty"` // "" = every version
	Decision string `json:"decision"`
	Reason   string `json:"reason,omitempty"`
	// Scope limits an allow (an exception) to one gate: all (default),
	// advisory, license, min_age (minimum release age) or reputation
	// (typosquat detection).
	Scope string `json:"scope,omitempty" enums:"all,advisory,license,min_age,reputation,signature,attestation"`
	// AcceptedAdvisoryIDs limits an advisory-scoped exception to these
	// advisories; another advisory still refuses the artifact.
	AcceptedAdvisoryIDs []string `json:"accepted_advisory_ids,omitempty"`
	// ExpiresAt ends the override; it must be in the future.
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
} //@name SetArtifactGovernanceOverrideRequest

// overrideResponse is one manual governance decision (denylist, isolate,
// or allow) set for an artifact.
type overrideResponse struct {
	Ecosystem string `json:"ecosystem"`
	// Hosted is true for an override of a package published to one of the
	// tenant's hosted registries and false for one of a mirror's.
	Hosted   bool   `json:"hosted"`
	Name     string `json:"name"`
	Version  string `json:"version,omitempty"`
	Decision string `json:"decision"`
	Reason   string `json:"reason,omitempty"`
	// SetBy is the id of the user who set it (absent: automated). Kept for
	// older clients; set_by_id is the same value under a clearer name.
	SetBy string `json:"set_by,omitempty"`
	// SetByID is the setter's user id; absent for an automated entry.
	SetByID string `json:"set_by_id,omitempty"`
	// SetByName is the setter's display name (their email); absent when
	// automated, when the user no longer exists, and on a POST response.
	SetByName string    `json:"set_by_name,omitempty"`
	SetAt     time.Time `json:"set_at"`
	// Scope is the gate an allow is limited to, or all.
	Scope               string     `json:"scope" enums:"all,advisory,license,min_age,reputation,signature,attestation"`
	AcceptedAdvisoryIDs []string   `json:"accepted_advisory_ids"`
	ExpiresAt           *time.Time `json:"expires_at,omitempty"`
	// FloorGates are the gates this exception covers that the organization
	// requires; absent when there are none.
	FloorGates []string `json:"floor_gates,omitempty"`
	// Status is "ineffective" when the organization's floors bar this exception
	// from waiving a gate it covers (it waives nothing there), otherwise "active".
	Status string `json:"status,omitempty" enums:"active,ineffective"`
} //@name ArtifactGovernanceOverride

// listMeta is paginationMeta plus the total and the batch capability.
type listMeta struct {
	NextCursor string `json:"next_cursor,omitempty"`
	HasMore    bool   `json:"has_more"`
	// Total counts every override matching the filters, independent of
	// cursor and limit.
	Total int `json:"total"`
	// Batch is always true: this server has POST .../governance/batch.
	Batch bool `json:"batch"`
} //@name ArtifactGovernanceListMeta

const (
	maxBatchEntries = 200
	maxReasonLen    = 1000
)

func toResponse(o Override, f tenancy.Floors) overrideResponse {
	floorGates, status := floorGatesOf(o, f.Engaged(o.Ecosystem)), "active"
	if len(floorGatesOf(o, f.Barred(o.Ecosystem))) > 0 {
		status = "ineffective"
	}
	eco, hosted := catalog.SplitEcosystem(o.Ecosystem)
	return overrideResponse{
		Ecosystem: eco,
		Hosted:    hosted,
		Name:      o.Name,
		Version:   o.Version,
		Decision:  o.Decision.String(),
		Reason:    o.Reason,
		SetBy:     o.SetBy,
		SetByID:   o.SetBy,
		SetByName: o.SetByName,
		SetAt:     o.SetAt,

		Scope:               scopeOrAll(o.Scope),
		AcceptedAdvisoryIDs: nonNil(o.AcceptedAdvisoryIDs),
		ExpiresAt:           o.ExpiresAt,
		FloorGates:          floorGates,
		Status:              status,
	}
}

// floorGateSet lists the gates an allow with scope can waive that an
// organization floor can require.
func floorGateSet(scope string) []string {
	if s := scopeOrAll(scope); s != ScopeAll {
		if slices.Contains(floorGateList, s) {
			return []string{s}
		}
		return nil
	}
	return floorGateList
}

var floorGateList = []string{policy.GateMinAge, policy.GateSignature, policy.GateAttestation, policy.GateAdvisory}

// floorGatesOf is the gates of required that allow override o covers; none for
// a block.
func floorGatesOf(o Override, required []string) []string {
	if o.Decision != policy.Allow {
		return nil
	}
	var out []string
	for _, g := range floorGateSet(o.Scope) {
		if slices.Contains(required, g) {
			out = append(out, g)
		}
	}
	return out
}

func scopeOrAll(scope string) string {
	if scope == "" {
		return ScopeAll
	}
	return scope
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// maxAcceptedAdvisories bounds one exception's accepted advisory list.
const maxAcceptedAdvisories = 100

// canonical is req with its name and version in the spelling overrides are
// stored and matched under.
func (r setOverrideRequest) canonical() setOverrideRequest {
	r.Name, r.Version = CanonicalKey(r.Ecosystem, r.Name, r.Version)
	return r
}

// addressed is req with its ecosystem the catalog ecosystem it and hosted
// name, which overrides are stored under.
func (r setOverrideRequest) addressed() (setOverrideRequest, error) {
	eco, err := catalog.AddressedEcosystem(r.Ecosystem, r.Hosted)
	r.Ecosystem, r.Hosted = eco, false
	return r, err
}

// buildOverride is the override a validated, canonical set request stores.
func buildOverride(req setOverrideRequest, decision policy.Decision, principal auth.Principal) Override {
	return Override{
		Ecosystem:           req.Ecosystem,
		Name:                req.Name,
		Version:             req.Version,
		Decision:            decision,
		Reason:              req.Reason,
		SetBy:               principal.UserID,
		Scope:               scopeOrAll(req.Scope),
		AcceptedAdvisoryIDs: req.AcceptedAdvisoryIDs,
		ExpiresAt:           req.ExpiresAt,
	}
}

// checkSet is the one validation of a set request, for the single and the
// batch endpoint alike. It returns the decision and the faults, named relative
// to the request. A decision that does not parse is the only fault reported.
// Ecosystem and name are the caller's to check.
func checkSet(req setOverrideRequest, floors tenancy.Floors, now time.Time) (policy.Decision, []api.FieldError) {
	decision, ok := parseDecision(req.Decision)
	if !ok {
		return decision, []api.FieldError{{Field: "decision", Message: "must be block or allow"}}
	}

	var faults []api.FieldError
	fault := func(field, msg string) { faults = append(faults, api.FieldError{Field: field, Message: msg}) }

	// Docker and Helm are pulled by digest as readily as by tag, and a
	// version-scoped override matches only the ref the client used (the
	// tag), so a digest pull of the same manifest slips past it. Keep these
	// whole-name only, hosted or mirrored. A chart published to a hosted Helm
	// registry is the exception: its versions are recorded with the digests
	// of their manifests and content, so a pull by digest is judged at its
	// version.
	if base, hosted := catalog.SplitEcosystem(req.Ecosystem); req.Version != "" &&
		(base == string(ecosystem.Docker) || base == string(ecosystem.Helm) && !hosted) {
		fault("version", "not allowed for "+req.Ecosystem+"; use a whole-name override")
	}

	scope := scopeOrAll(req.Scope)
	scopeOK := slices.Contains(Scopes, scope)
	switch {
	case !scopeOK:
		fault("scope", "must be one of "+strings.Join(Scopes, ", "))
	case scope != ScopeAll && decision != policy.Allow:
		fault("scope", "only an allow can be scoped")
	}
	if len(req.AcceptedAdvisoryIDs) > 0 && scope != policy.GateAdvisory {
		fault("accepted_advisory_ids", "only an advisory-scoped allow accepts advisories")
	}
	if len(req.AcceptedAdvisoryIDs) > maxAcceptedAdvisories || slices.Contains(req.AcceptedAdvisoryIDs, "") {
		fault("accepted_advisory_ids", fmt.Sprintf("must be at most %d non-empty ids", maxAcceptedAdvisories))
	}
	if req.ExpiresAt != nil && !req.ExpiresAt.After(now) {
		fault("expires_at", "must be in the future")
	}
	if decision == policy.Allow && strings.TrimSpace(req.Reason) == "" {
		fault("reason", "required for an allow")
	}
	if len(req.Reason) > maxReasonLen {
		fault("reason", "must be at most 1000 characters")
	}

	if decision == policy.Allow && scopeOK {
		probe := Override{Ecosystem: req.Ecosystem, Decision: policy.Allow, Scope: scope}
		if barred := floorGatesOf(probe, floors.Barred(req.Ecosystem)); len(barred) > 0 {
			msg := "your organization requires " + strings.Join(barred, ", ") + " and does not allow exceptions to it; scope the exception to a check it does not require, or ask an organization owner to set floor_exceptions to allow"
			if scope == ScopeAll {
				msg = "an exception for every check would waive " + strings.Join(barred, ", ") + ", which your organization requires and does not allow exceptions to; scope the exception to a check it does not require, or ask an organization owner to set floor_exceptions to allow"
			}
			fault("scope", msg)
		}
	}
	return decision, faults
}

// setFaultSummary is the top-level message of a single set request's faults.
func setFaultSummary(ecosystem string, faults []api.FieldError) string {
	switch faults[0].Field {
	case "decision":
		return "decision must be block or allow"
	case "version":
		return "a " + ecosystem + " override cannot be scoped to one version: it is pulled by digest as well as by tag, so scope it to the whole name instead"
	}
	return "invalid override"
}

// guarded is o with the gates floors bar it from waiving marked, as an
// evaluation read would see it.
func guarded(o Override, floors tenancy.Floors) Override {
	if o.Decision == policy.Allow {
		o.Barred = floors.Barred(o.Ecosystem)
	}
	return o
}

// overrideAuditAction names the audit event for setting o. An allow is an
// exception, named for the check it waives.
func overrideAuditAction(o Override) string {
	if o.Decision != policy.Allow {
		return "artifact." + o.Decision.String()
	}
	switch scopeOrAll(o.Scope) {
	case policy.GateAdvisory:
		return "artifact.exception.vulnerability"
	case policy.GateLicense:
		return "artifact.exception.license"
	case policy.GateMinAge:
		return "artifact.exception.release_age"
	case policy.GateReputation:
		return "artifact.exception.reputation"
	case policy.GateSignature:
		return "artifact.exception.signature"
	case policy.GateAttestation:
		return "artifact.exception.attestation"
	default:
		return "artifact.exception.all"
	}
}

// clearAuditAction names the audit event for removing previous.
func clearAuditAction(previous Override) string {
	if previous.Decision == policy.Allow {
		return "artifact.exception.removed"
	}
	return "artifact.governance_clear"
}

// overrideAuditMetadata records everything o was set with, so the audit trail
// alone explains what was waived or refused, for which versions and until when.
func overrideAuditMetadata(o Override, reason string) map[string]any {
	eco, hosted := catalog.SplitEcosystem(o.Ecosystem)
	m := map[string]any{
		"decision":   o.Decision.String(),
		"ecosystem":  eco,
		"package":    o.Name,
		"applies_to": "every_version",
	}
	if hosted {
		m["hosted"] = true
	}
	if o.Version != "" {
		m["applies_to"] = "version"
		m["version"] = o.Version
	}
	if reason != "" {
		m["reason"] = reason
	}
	if o.Decision != policy.Allow {
		return m
	}
	m["scope"] = scopeOrAll(o.Scope)
	switch {
	case len(o.AcceptedAdvisoryIDs) > 0:
		m["accepted_advisory_ids"] = o.AcceptedAdvisoryIDs
	case scopeOrAll(o.Scope) == policy.GateAdvisory:
		m["accepted_advisory_ids"] = "any"
	}
	if o.ExpiresAt != nil {
		m["expires_at"] = o.ExpiresAt.UTC().Format(time.RFC3339)
	} else {
		m["expires_at"] = "never"
	}
	return m
}

// setAuditMetadata is overrideAuditMetadata for an override just set: it also
// names the organization-required gates the exception covers.
func setAuditMetadata(o Override, reason string, f tenancy.Floors) map[string]any {
	m := overrideAuditMetadata(o, reason)
	if gates := floorGatesOf(o, f.Engaged(o.Ecosystem)); len(gates) > 0 {
		m["floor_gates"] = gates
	}
	return m
}

// overrideChanges is how next differs from prev, the override it replaced;
// empty when there was none.
func overrideChanges(prev Override, had bool, next Override) audit.Changes {
	ch := audit.Changes{}
	if !had {
		return ch
	}
	before, after := overrideAuditMetadata(prev, prev.Reason), overrideAuditMetadata(next, next.Reason)
	for k, v := range after {
		ch.Set(k, before[k], v)
	}
	for k, v := range before {
		if _, ok := after[k]; !ok {
			ch.Set(k, v, nil)
		}
	}
	return ch
}

// clearAuditMetadata describes removing previous (when there was one).
func clearAuditMetadata(previous Override, had bool, reason string) map[string]any {
	if had {
		return overrideAuditMetadata(previous, reason)
	}
	if reason == "" {
		return nil
	}
	return map[string]any{"reason": reason}
}

// existingOverride returns the override stored exactly for art (its version,
// or the whole package when art has none), for describing its removal.
func existingOverride(ctx context.Context, store Store, tenantID string, art registry.Artifact) (Override, bool) {
	// GetOverride answers with the one that applies, which a block of the whole
	// package can be instead.
	if lister, ok := store.(PackageOverrideLister); ok {
		overrides, err := lister.PackageOverrides(ctx, tenantID, art.Ecosystem, art.Name, art.Hosted)
		if err == nil {
			names, versions := Spellings(art.Ecosystem, art.Name, art.Version)
			for _, o := range overrides {
				if slices.Contains(names, o.Name) && slices.Contains(versions, o.Version) {
					return o, true
				}
			}
			return Override{}, false
		}
	}
	o, found, err := store.GetOverride(ctx, tenantID, art)
	if err != nil || !found || o.Version != art.Version {
		return Override{}, false
	}
	return o, true
}

// syncBlockedIndex marks the tenant's indexed refusals covered by o as
// excepted, and returns refusals o no longer covers to active. cleared
// means the override was removed. by is the actor who changed o.
func syncBlockedIndex(ctx context.Context, blocked blockindex.Store, tenantID string, o Override, cleared bool, by string) {
	if blocked == nil {
		return
	}
	all := Override{Scope: ScopeAll}.Gates()
	if err := blocked.MarkExcepted(ctx, tenantID, o.Ecosystem, o.Name, o.Version, all, false, blockindex.Change{}); err != nil {
		slog.WarnContext(ctx, "blockindex: clear exception", "err", err)
	}
	if cleared {
		// A removed block no longer refuses anything, so its entries stop
		// hiding versions from listings. If something else still refuses
		// the artifact, its next refusal makes the entry active again.
		ch := blockindex.Change{By: by, Cause: blockindex.CauseBlockRemoved}
		if err := blocked.Resolve(ctx, tenantID, o.Ecosystem, o.Name, o.Version, []string{policy.GateGovernance}, ch); err != nil {
			slog.WarnContext(ctx, "blockindex: resolve cleared block", "err", err)
		}
		return
	}
	if o.Decision != policy.Allow {
		return
	}
	ch := blockindex.Change{By: by, Cause: blockindex.CauseException}
	if err := blocked.MarkExcepted(ctx, tenantID, o.Ecosystem, o.Name, o.Version, o.Gates(), true, ch); err != nil {
		slog.WarnContext(ctx, "blockindex: mark exception", "err", err)
	}
}

// RegisterAdminRoutes registers manual artifact governance (denylist/
// isolate) CRUD under /api/v1/tenants/:tenant_id/artifacts/governance —
// see cache.BlocklistChecker's doc (kurra repo) for how Checker enforces
// this on the fetch path. Gated per-route on the governance:read/write
// split: GET routes need only governance:read (admin, security_manager,
// auditor), POST/DELETE need governance:write (admin, security_manager). auditLogger is optional; nil just means these events go
// unrecorded, same posture as every other optional audit call site (see
// revokeUserSessionsHandler in the kurra repo). invalidate is likewise
// optional (nil means Checker.Check isn't cached, e.g. an OSS/no-cache
// build) — see cache.BlocklistInvalidator's doc.
func RegisterAdminRoutes(admin *gin.RouterGroup, store Store, auditLogger *audit.Logger, invalidate cache.BlocklistInvalidator, blocked blockindex.Store, opts ...RouteOption) {
	var cfg routeConfig
	for _, o := range opts {
		o(&cfg)
	}
	gov := admin.Group("/tenants/:tenant_id/artifacts/governance")
	gov.POST("", api.RequireAdminPermission(rbac.PermissionGovernanceWrite), setOverrideHandler(store, auditLogger, invalidate, blocked, cfg.floors))
	gov.DELETE("", api.RequireAdminPermission(rbac.PermissionGovernanceWrite), clearOverrideHandler(store, auditLogger, invalidate, blocked))
	gov.GET("", api.RequireAdminPermission(rbac.PermissionGovernanceRead), listOverridesHandler(store, cfg.floors))
	gov.POST("/batch", api.RequireAdminPermission(rbac.PermissionGovernanceWrite), batchHandler(store, auditLogger, invalidate, blocked, cfg.floors))
}

// RouteOption configures RegisterAdminRoutes.
type RouteOption func(*routeConfig)

type routeConfig struct {
	floors tenancy.FloorResolver
}

// WithFloors makes the routes refuse exceptions the tenant's organization bars
// and report which stored ones are ineffective. Without it no organization
// floors are known, so none are enforced at write time.
func WithFloors(r tenancy.FloorResolver) RouteOption {
	return func(c *routeConfig) { c.floors = r }
}

// floorsFor resolves the floors that bind tenantID, writing a 500 when they
// cannot be read. A nil resolver knows of no floors.
func floorsFor(c *gin.Context, r tenancy.FloorResolver, tenantID string) (tenancy.Floors, bool) {
	if r == nil {
		return tenancy.FloorsOf(nil), true
	}
	f, err := r.Floors(c.Request.Context(), tenantID)
	if err != nil {
		api.WriteInternalError(c, err, "resolve organization floors")
		return tenancy.Floors{}, false
	}
	return f, true
}

// @Summary		Denylist, isolate, or allow an artifact
// @Description	Requires the `security_manager` role (or the `admin` role) on `tenant_id`. decision is "block" (refuse every pull) or "allow" (an exception that lets the artifact through despite an automated block, optionally scoped and expiring); re-setting an existing override replaces it. An allow needs a reason. When the organization requires a check (minimum release age, registry signature, build attestation or advisory blocking) and its `floor_exceptions` setting is not `allow`, an allow that covers that check is refused with a 422 and, if one is stored anyway, waives nothing there (`status` is `ineffective`); scope it to a check the organization does not require.
// @Tags			governance
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string				true	"Tenant ID"
// @Param			body		body	setOverrideRequest	true	"Override"
// @Success		201	{object}	overrideResponse
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: malformed body"
// @Failure		422	{object}	api.ErrorEnvelope	"validation_error: missing ecosystem/name, an invalid decision, scope or expiry, an allow without a reason, or an exception the organization's floors bar"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/artifacts/governance [post]
func setOverrideHandler(store Store, auditLogger *audit.Logger, invalidate cache.BlocklistInvalidator, blocked blockindex.Store, floorResolver tenancy.FloorResolver) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !api.SameAdminTenant(c, tenantID) {
			return
		}

		var req setOverrideRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, "invalid request body")
			return
		}
		if req.Ecosystem == "" || req.Name == "" {
			api.WriteError(c, http.StatusUnprocessableEntity, api.CodeValidationError, "ecosystem and name are required",
				api.FieldError{Field: "ecosystem", Message: "required"}, api.FieldError{Field: "name", Message: "required"})
			return
		}
		req, err := req.addressed()
		if err != nil {
			api.WriteError(c, http.StatusUnprocessableEntity, api.CodeValidationError, err.Error(),
				api.FieldError{Field: "ecosystem", Message: err.Error()})
			return
		}
		req = req.canonical()
		floors, ok := floorsFor(c, floorResolver, tenantID)
		if !ok {
			return
		}
		decision, faults := checkSet(req, floors, time.Now())
		if len(faults) > 0 {
			api.WriteError(c, http.StatusUnprocessableEntity, api.CodeValidationError, setFaultSummary(req.Ecosystem, faults), faults...)
			return
		}

		principal := api.PrincipalFrom(c)
		art := registry.Artifact{Ecosystem: req.Ecosystem, Name: req.Name, Version: req.Version}
		previous, hadPrevious := existingOverride(c.Request.Context(), store, tenantID, art)
		override, err := store.SetOverride(c.Request.Context(), tenantID, buildOverride(req, decision, principal))
		if err != nil {
			api.WriteInternalError(c, err, "set artifact governance override")
			return
		}

		if invalidate != nil {
			invalidate.Invalidate(tenantID, req.Ecosystem, req.Name)
		}
		syncBlockedIndex(c.Request.Context(), blocked, tenantID, guarded(override, floors), false, principal.Actor())

		if auditLogger != nil {
			if err := auditLogger.Record(c.Request.Context(), audit.Event{
				Actor:    principal.Actor(),
				Action:   overrideAuditAction(override),
				Artifact: art.CacheKey(),
				TenantID: tenantID,
				Metadata: overrideChanges(previous, hadPrevious, override).Apply(setAuditMetadata(override, req.Reason, floors)),
			}); err != nil {
				slog.WarnContext(c.Request.Context(), "audit record failed", "err", err)
			}
		}

		c.JSON(http.StatusCreated, toResponse(override, floors))
	}
}

// @Summary		Clear an artifact's governance override
// @Description	Requires the `security_manager` role (or the `admin` role) on `tenant_id`.
// @Description	ecosystem/name/version are passed as query parameters rather than path segments,
// @Description	since a package name or path can itself contain "/". version omitted clears the
// @Description	whole-name override, not any version-specific one underneath it.
// @Tags			governance
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			ecosystem	query	string	true	"Ecosystem"
// @Param			hosted		query	bool	false	"true for the package published to a hosted registry, false (the default) for the mirrors' package of that name"
// @Param			name		query	string	true	"Package name"
// @Param			version		query	string	false	"Version: omitted clears the whole-name override"
// @Param			reason		query	string	false	"Why it is being released; recorded in the audit event (a JSON body {reason} is accepted too)"
// @Success		204	"no body"
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: missing ecosystem/name, or an unreadable body"
// @Failure		422	{object}	api.ErrorEnvelope	"validation_error: reason longer than 1000 characters"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/artifacts/governance [delete]
func clearOverrideHandler(store Store, auditLogger *audit.Logger, invalidate cache.BlocklistInvalidator, blocked blockindex.Store) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !api.SameAdminTenant(c, tenantID) {
			return
		}

		ecosystem, err := api.AddressedEcosystem(c)
		if err != nil {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, err.Error())
			return
		}
		name, version := c.Query("name"), c.Query("version")
		if ecosystem == "" || name == "" {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, "ecosystem and name query parameters are required")
			return
		}
		name, version = CanonicalKey(ecosystem, name, version)
		reason := c.Query("reason")
		if reason == "" && c.Request.ContentLength != 0 {
			var body struct {
				Reason string `json:"reason"`
			}
			if err := c.ShouldBindJSON(&body); err != nil && !errors.Is(err, io.EOF) {
				api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, "invalid request body")
				return
			}
			reason = body.Reason
		}
		if len(reason) > maxReasonLen {
			api.WriteError(c, http.StatusUnprocessableEntity, api.CodeValidationError, "reason is too long",
				api.FieldError{Field: "reason", Message: "must be at most 1000 characters"})
			return
		}

		art := registry.Artifact{Ecosystem: ecosystem, Name: name, Version: version}
		previous, hadPrevious := existingOverride(c.Request.Context(), store, tenantID, art)
		if err := store.ClearOverride(c.Request.Context(), tenantID, ecosystem, name, version); err != nil {
			api.WriteInternalError(c, err, "clear artifact governance override")
			return
		}

		if invalidate != nil {
			invalidate.Invalidate(tenantID, ecosystem, name)
		}
		syncBlockedIndex(c.Request.Context(), blocked, tenantID, Override{Ecosystem: ecosystem, Name: name, Version: version}, true, api.PrincipalFrom(c).Actor())

		if auditLogger != nil {
			action := "artifact.governance_clear"
			if hadPrevious {
				action = clearAuditAction(previous)
			}
			if err := auditLogger.Record(c.Request.Context(), audit.Event{
				Actor:    api.PrincipalFrom(c).Actor(),
				Action:   action,
				Artifact: art.CacheKey(),
				TenantID: tenantID,
				Metadata: clearAuditMetadata(previous, hadPrevious, reason),
			}); err != nil {
				slog.WarnContext(c.Request.Context(), "audit record failed", "err", err)
			}
		}

		c.AbortWithStatus(http.StatusNoContent)
	}
}

// @Summary		List a tenant's artifact governance overrides
// @Description	Requires the `governance:read` permission on `tenant_id` (held by the `admin`, `security_manager` and `auditor` roles).
// @Description	With no query parameters, every override is returned (the original behaviour); `meta` is always present (total, batch) and `has_more` is false.
// @Description	Filters: decision (block, allow; comma-separated or repeated), ecosystem (comma-separated or repeated; covers the ecosystem's mirrors' packages and those published to its hosted registries), hosted (true or false narrows to one of the two; alone it covers every ecosystem), q (case-insensitive substring of name or reason), set_by (user ids and/or "automated"; comma-separated or repeated).
// @Description	sort is set_at (default) or name; dir (alias order) is asc or desc (default desc). Rows are only truncated when limit or cursor is given: limit (default 50 once paging, max 200) with the opaque cursor from meta.next_cursor. meta.total counts every row matching the filters, so limit=1&decision=block is a cheap count.
// @Tags			governance
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			decision	query	string	false	"Filter by decision, comma-separated or repeated (block, allow)"
// @Param			ecosystem	query	string	false	"Filter by ecosystem, comma-separated or repeated"
// @Param			hosted		query	bool	false	"true for overrides of packages published to a hosted registry only, false for mirrors' only"
// @Param			q			query	string	false	"Substring of name or reason"
// @Param			set_by		query	string	false	"Filter by setter: user ids and/or the word automated, comma-separated or repeated"
// @Param			sort		query	string	false	"set_at (default) or name"
// @Param			dir			query	string	false	"asc or desc (default desc); order is accepted as an alias"
// @Param			cursor		query	string	false	"Opaque pagination cursor from a prior response's meta.next_cursor"
// @Param			limit		query	int		false	"Page size (default 50 when paging, max 200); omitted returns every match"
// @Success		200	{object}	object{data=[]overrideResponse,meta=listMeta}
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: invalid cursor"
// @Failure		422	{object}	api.ErrorEnvelope	"validation_error: invalid decision, ecosystem, hosted, set_by, sort or dir"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/artifacts/governance [get]
func listOverridesHandler(store Store, floorResolver tenancy.FloorResolver) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !api.SameAdminTenant(c, tenantID) {
			return
		}

		f, ferr := parseListFilter(c)
		if ferr != nil {
			api.WriteError(c, http.StatusUnprocessableEntity, api.CodeValidationError, ferr.Message, *ferr)
			return
		}

		page, err := store.ListOverridesPage(c.Request.Context(), tenantID, f)
		if errors.Is(err, pagination.ErrInvalidCursor) {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, "invalid cursor")
			return
		}
		if err != nil {
			api.WriteInternalError(c, err, "list artifact governance overrides")
			return
		}
		floors, ok := floorsFor(c, floorResolver, tenantID)
		if !ok {
			return
		}
		resp := make([]overrideResponse, len(page.Rows))
		for i, o := range page.Rows {
			resp[i] = toResponse(o, floors)
		}
		c.JSON(http.StatusOK, gin.H{
			"data": resp,
			"meta": listMeta{NextCursor: page.NextCursor, HasMore: page.HasMore, Total: page.Total, Batch: true},
		})
	}
}

// listValues reads a repeatable and/or comma-separated query parameter.
func listValues(c *gin.Context, key string) []string {
	var out []string
	for _, raw := range c.QueryArray(key) {
		for _, v := range strings.Split(raw, ",") {
			if v = strings.TrimSpace(v); v != "" {
				out = append(out, v)
			}
		}
	}
	return out
}

func parseDecision(s string) (policy.Decision, bool) {
	switch s {
	case "block":
		return policy.Block, true
	case "allow":
		return policy.Allow, true
	}
	return 0, false
}

func parseListFilter(c *gin.Context) (ListFilter, *api.FieldError) {
	f := ListFilter{
		Query:  strings.TrimSpace(c.Query("q")),
		SetBy:  listValues(c, "set_by"),
		Sort:   SortSetAt,
		Desc:   true,
		Cursor: c.Query("cursor"),
	}
	var fault *api.FieldError
	if f.Ecosystems, fault = api.FilteredEcosystems(c, listValues(c, "ecosystem")); fault != nil {
		return f, fault
	}
	for _, v := range listValues(c, "decision") {
		d, ok := parseDecision(v)
		if !ok {
			return f, &api.FieldError{Field: "decision", Message: "must be block or allow"}
		}
		f.Decisions = append(f.Decisions, d)
	}
	for _, v := range f.SetBy {
		if _, err := uuid.Parse(v); err != nil && v != SetByAutomated {
			return f, &api.FieldError{Field: "set_by", Message: `must be user ids or "automated"`}
		}
	}
	switch v := c.Query("sort"); v {
	case "":
	case SortSetAt, SortName:
		f.Sort = v
	default:
		return f, &api.FieldError{Field: "sort", Message: "must be set_at or name"}
	}
	dir := c.Query("dir")
	if dir == "" {
		dir = c.Query("order")
	}
	switch dir {
	case "", "desc":
	case "asc":
		f.Desc = false
	default:
		return f, &api.FieldError{Field: "dir", Message: "must be asc or desc"}
	}
	// Truncate only when paging was asked for: no limit and no cursor
	// keeps the original full-list behaviour.
	f.Limit, _ = strconv.Atoi(c.Query("limit"))
	if f.Limit < 0 {
		f.Limit = 0
	}
	if f.Limit == 0 && f.Cursor != "" {
		f.Limit = pagination.DefaultLimit
	}
	return f, nil
}

type batchEntry struct {
	Action    string `json:"action"` // "set" or "clear"
	Ecosystem string `json:"ecosystem"`
	// Hosted is that of the single POST.
	Hosted   bool   `json:"hosted,omitempty"`
	Name     string `json:"name"`
	Version  string `json:"version,omitempty"`
	Decision string `json:"decision,omitempty"` // set only
	Reason   string `json:"reason,omitempty"`
	// Scope, AcceptedAdvisoryIDs and ExpiresAt are those of the single POST
	// and apply to a set of an allow only.
	Scope               string     `json:"scope,omitempty" enums:"all,advisory,license,min_age,reputation,signature,attestation"`
	AcceptedAdvisoryIDs []string   `json:"accepted_advisory_ids,omitempty"`
	ExpiresAt           *time.Time `json:"expires_at,omitempty"`
} //@name ArtifactGovernanceBatchEntry

// request is the set request e carries.
func (e batchEntry) request() setOverrideRequest {
	return setOverrideRequest{
		Ecosystem: e.Ecosystem, Hosted: e.Hosted, Name: e.Name, Version: e.Version, Decision: e.Decision, Reason: e.Reason,
		Scope: e.Scope, AcceptedAdvisoryIDs: e.AcceptedAdvisoryIDs, ExpiresAt: e.ExpiresAt,
	}
}

type batchRequest struct {
	Entries []batchEntry `json:"entries"`
} //@name ArtifactGovernanceBatchRequest

type batchResult struct {
	Index     int               `json:"index"`
	Action    string            `json:"action"`
	Ecosystem string            `json:"ecosystem"`
	Hosted    bool              `json:"hosted"`
	Name      string            `json:"name"`
	Version   string            `json:"version,omitempty"`
	Status    string            `json:"status"` // "applied"
	Override  *overrideResponse `json:"override,omitempty"`
} //@name ArtifactGovernanceBatchResult

// @Summary		Set or clear many artifact governance overrides atomically
// @Description	Requires the `security_manager` role (or the `admin` role) on `tenant_id`, like the single POST and DELETE. Release is action "clear", Isolate/Denylist/Escalate is action "set" with a decision; a set takes the same fields and is held to the same rules as the single POST (scope, accepted_advisory_ids, expires_at, a reason for an allow, the organization's floors). Every entry is validated first; if any is invalid nothing is applied and a 422 lists each fault under details (field "entries[i].field"). Otherwise all entries are applied in one transaction (all or nothing; clearing a row that is not there is not an error). One audit event is recorded per entry. Between 1 and 200 entries.
// @Tags			governance
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string			true	"Tenant ID"
// @Param			body		body	batchRequest	true	"Entries"
// @Success		200	{object}	object{data=[]batchResult}
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: malformed body"
// @Failure		422	{object}	api.ErrorEnvelope	"validation_error: no entries, too many, or invalid entries (nothing applied)"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error (nothing applied)"
// @Router			/api/v1/tenants/{tenant_id}/artifacts/governance/batch [post]
func batchHandler(store Store, auditLogger *audit.Logger, invalidate cache.BlocklistInvalidator, blocked blockindex.Store, floorResolver tenancy.FloorResolver) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !api.SameAdminTenant(c, tenantID) {
			return
		}

		var req batchRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, "invalid request body")
			return
		}
		if len(req.Entries) == 0 || len(req.Entries) > maxBatchEntries {
			api.WriteError(c, http.StatusUnprocessableEntity, api.CodeValidationError,
				fmt.Sprintf("entries must have between 1 and %d items", maxBatchEntries),
				api.FieldError{Field: "entries", Message: fmt.Sprintf("must have between 1 and %d items", maxBatchEntries)})
			return
		}

		floors, ok := floorsFor(c, floorResolver, tenantID)
		if !ok {
			return
		}

		principal := api.PrincipalFrom(c)
		var faults []api.FieldError
		fault := func(i int, field, msg string) {
			faults = append(faults, api.FieldError{Field: fmt.Sprintf("entries[%d].%s", i, field), Message: msg})
		}
		now := time.Now()
		ops := make([]BatchOp, len(req.Entries))
		for i, e := range req.Entries {
			if e.Ecosystem == "" {
				fault(i, "ecosystem", "required")
			}
			sreq, err := e.request().addressed()
			if err != nil {
				fault(i, "ecosystem", err.Error())
			}
			sreq = sreq.canonical()
			e.Ecosystem, e.Hosted, e.Name, e.Version = sreq.Ecosystem, false, sreq.Name, sreq.Version
			req.Entries[i] = e
			if e.Name == "" {
				fault(i, "name", "required")
			}
			var op BatchOp
			switch e.Action {
			case "clear":
				if len(e.Reason) > maxReasonLen {
					fault(i, "reason", "must be at most 1000 characters")
				}
				op = BatchOp{Clear: true, Override: Override{Ecosystem: e.Ecosystem, Name: e.Name, Version: e.Version, Reason: e.Reason, SetBy: principal.UserID}}
			case "set":
				d, fs := checkSet(sreq, floors, now)
				for _, f := range fs {
					fault(i, f.Field, f.Message)
				}
				op = BatchOp{Override: buildOverride(sreq, d, principal)}
			default:
				fault(i, "action", "must be set or clear")
			}
			ops[i] = op
		}
		if len(faults) > 0 {
			api.WriteError(c, http.StatusUnprocessableEntity, api.CodeValidationError, "one or more entries are invalid; nothing was applied", faults...)
			return
		}

		type prior struct {
			o   Override
			had bool
		}
		priors := make([]prior, len(ops))
		if auditLogger != nil {
			for i, op := range ops {
				art := registry.Artifact{Ecosystem: op.Override.Ecosystem, Name: op.Override.Name, Version: op.Override.Version}
				priors[i].o, priors[i].had = existingOverride(c.Request.Context(), store, tenantID, art)
			}
		}
		stored, err := store.ApplyBatch(c.Request.Context(), tenantID, ops)
		if err != nil {
			api.WriteInternalError(c, err, "apply artifact governance batch")
			return
		}

		results := make([]batchResult, len(ops))
		for i, e := range req.Entries {
			if invalidate != nil {
				invalidate.Invalidate(tenantID, e.Ecosystem, e.Name)
			}
			if ops[i].Clear {
				syncBlockedIndex(c.Request.Context(), blocked, tenantID, ops[i].Override, true, principal.Actor())
			} else {
				syncBlockedIndex(c.Request.Context(), blocked, tenantID, guarded(stored[i], floors), false, principal.Actor())
			}
			eco, hosted := catalog.SplitEcosystem(e.Ecosystem)
			res := batchResult{Index: i, Action: e.Action, Ecosystem: eco, Hosted: hosted, Name: e.Name, Version: e.Version, Status: "applied"}
			action, metadata := "artifact.governance_clear", clearAuditMetadata(priors[i].o, priors[i].had, e.Reason)
			if !ops[i].Clear {
				r := toResponse(stored[i], floors)
				res.Override = &r
				action = overrideAuditAction(stored[i])
				metadata = overrideChanges(priors[i].o, priors[i].had, stored[i]).Apply(setAuditMetadata(stored[i], e.Reason, floors))
			}
			results[i] = res
			if auditLogger != nil {
				art := registry.Artifact{Ecosystem: e.Ecosystem, Name: e.Name, Version: e.Version}
				if err := auditLogger.Record(c.Request.Context(), audit.Event{
					Actor:    principal.Actor(),
					Action:   action,
					Artifact: art.CacheKey(),
					TenantID: tenantID,
					Metadata: metadata,
				}); err != nil {
					slog.WarnContext(c.Request.Context(), "audit record failed", "err", err)
				}
			}
		}
		c.JSON(http.StatusOK, gin.H{"data": results})
	}
}
