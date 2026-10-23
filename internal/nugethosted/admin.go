package nugethosted

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/nugetpackage"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
)

// RegistryLookup finds a registry of a tenant by id (registries.Store). GetAny
// also finds a removed registry, for purging its content.
type RegistryLookup interface {
	Get(ctx context.Context, tenantID, id string) (registries.Registry, error)
	GetAny(ctx context.Context, tenantID, id string) (registries.Registry, error)
}

// RegisterRoutes registers the admin-API endpoints for the packages of a
// hosted NuGet registry. The deprecation routes check nuget:publish in the
// handlers, so a refused attempt is audited with the registry it named.
func (e *Handler) RegisterRoutes(admin *gin.RouterGroup, regs RegistryLookup) {
	if regs == nil {
		return
	}
	packages := admin.Group("/tenants/:tenant_id/registries/:registry_id/nuget-packages")
	packages.PUT("/:id/versions/:version/deprecation", e.deprecateHandler(regs))
	packages.DELETE("/:id/versions/:version/deprecation", e.undeprecateHandler(regs))
	e.registerRemovalRoutes(packages, regs)
}

// hostedNuGetRegistry loads the hosted NuGet registry of the request, writing
// the error and returning false when there is none. includeRemoved also finds
// a removed registry, for purging.
func hostedNuGetRegistry(c *gin.Context, regs RegistryLookup, includeRemoved bool) (registries.Registry, bool) {
	tenantID := c.Param("tenant_id")
	if !api.SameAdminTenant(c, tenantID) {
		return registries.Registry{}, false
	}
	id := c.Param("registry_id")
	if uuid.Validate(id) != nil {
		api.RegistryNotFound(c)
		return registries.Registry{}, false
	}
	lookup := regs.Get
	if includeRemoved {
		lookup = regs.GetAny
	}
	reg, err := lookup(c.Request.Context(), tenantID, id)
	if err != nil || reg.Ecosystem != ecosystem.NuGet {
		if err != nil && !errors.Is(err, registries.ErrNotFound) {
			api.WriteInternalError(c, err, "nuget registry lookup")
			return reg, false
		}
		api.RegistryNotFound(c)
		return reg, false
	}
	if reg.Kind != registries.KindHosted {
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "registry is a mirror; only hosted registries hold pushed packages")
		return reg, false
	}
	return reg, true
}

// DeprecationRequest is the body of a deprecation.
type DeprecationRequest struct {
	// Reasons are one or more of Legacy, CriticalBugs and Other.
	Reasons []string `json:"reasons" enums:"Legacy,CriticalBugs,Other"`
	// Message is free text shown with the deprecation.
	Message string `json:"message,omitempty"`
	// AlternatePackage names the package to use instead.
	AlternatePackage *DeprecationAlternate `json:"alternate_package,omitempty"`
} //@name NuGetDeprecationRequest

// DeprecationAlternate is the package a deprecation points to instead.
type DeprecationAlternate struct {
	// ID is the alternate package's id.
	ID string `json:"id"`
	// Range is a NuGet version range of it; empty means any version.
	Range string `json:"range,omitempty"`
} //@name NuGetDeprecationAlternate

// DeprecationResponse is a version's deprecation after a change.
type DeprecationResponse struct {
	ID string `json:"id"`
	// Version is the version's canonical form.
	Version          string                `json:"version"`
	Deprecated       bool                  `json:"deprecated"`
	Reasons          []string              `json:"reasons,omitempty"`
	Message          string                `json:"message,omitempty"`
	AlternatePackage *DeprecationAlternate `json:"alternate_package,omitempty"`
} //@name NuGetDeprecationResponse

// deprecateHandler marks a version deprecated: NuGet's one client convention
// for steering users away from a version without removing it. Registration
// carries the deprecation and `dotnet list package --deprecated` and Visual
// Studio show it. It is a flag, not a removal: the version stays listed and
// downloadable, nothing is tombstoned or purged, the flag is reversible, and
// it is not gated on the hosted-registry license.
//
// @Summary		Deprecate a NuGet package version of a hosted registry
// @Description	Requires the `nuget:publish` permission on `tenant_id`. Sets the version's
// @Description	deprecation: its registration entry carries the reasons, message and
// @Description	alternate package, and `dotnet list package --deprecated` and Visual Studio
// @Description	show it. The id and version are matched as NuGet matches them. It is not a
// @Description	removal: the version stays listed and downloadable, nothing is tombstoned and
// @Description	the flag is reversible (DELETE). Setting the deprecation the version already
// @Description	has changes nothing. Every attempt is audited. Not gated on the
// @Description	hosted-registry license.
// @Description	https://learn.microsoft.com/nuget/api/registration-base-url-resource#package-deprecation
// @Tags			publish
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string				true	"Tenant ID"
// @Param			registry_id	path	string				true	"Hosted NuGet registry ID"
// @Param			id			path	string				true	"Package ID"
// @Param			version		path	string				true	"Version, in any spelling"
// @Param			body		body	DeprecationRequest	true	"Reasons, message and alternate package"
// @Success		200	{object}	DeprecationResponse
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: malformed body or deprecation"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or missing the nuget:publish permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: unknown registry, package or version"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the registry is a mirror"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/nuget-packages/{id}/versions/{version}/deprecation [put]
func (e *Handler) deprecateHandler(regs RegistryLookup) gin.HandlerFunc {
	return e.setDeprecation(regs, true)
}

// undeprecateHandler clears a version's deprecation.
//
// @Summary		Clear the deprecation of a NuGet package version of a hosted registry
// @Description	Requires the `nuget:publish` permission on `tenant_id`. Clears the version's
// @Description	deprecation; clearing one that is not set changes nothing. Every attempt is
// @Description	audited. Not gated on the hosted-registry license.
// @Tags			publish
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Hosted NuGet registry ID"
// @Param			id			path	string	true	"Package ID"
// @Param			version		path	string	true	"Version, in any spelling"
// @Success		200	{object}	DeprecationResponse
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or missing the nuget:publish permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: unknown registry, package or version"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the registry is a mirror"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/nuget-packages/{id}/versions/{version}/deprecation [delete]
func (e *Handler) undeprecateHandler(regs RegistryLookup) gin.HandlerFunc {
	return e.setDeprecation(regs, false)
}

func (e *Handler) setDeprecation(regs RegistryLookup, deprecate bool) gin.HandlerFunc {
	op := opUndeprec
	if deprecate {
		op = opDeprecate
	}
	return func(c *gin.Context) {
		reg, ok := hostedNuGetRegistry(c, regs, false)
		if !ok {
			return
		}
		id, version := c.Param("id"), c.Param("version")
		w := &writeCall{h: e, c: c, reg: reg, principal: api.PrincipalFrom(c), op: op, name: id, version: version, admin: true}
		if !w.requirePermission(rbac.PermissionNuGetPublish) {
			return
		}

		var d *nugetpackage.Deprecation
		if deprecate {
			var req DeprecationRequest
			if err := api.BindJSONErr(c, &req); err != nil {
				if errors.Is(err, api.ErrBodyTooLarge) {
					w.fail(http.StatusRequestEntityTooLarge, hosted.OutcomeRefused, api.ErrBodyTooLarge.Error())
					return
				}
				w.fail(http.StatusBadRequest, hosted.OutcomeRefused, "invalid request body")
				return
			}
			parsed := nugetpackage.Deprecation{Reasons: req.Reasons, Message: req.Message}
			if req.AlternatePackage != nil {
				parsed.AlternateID, parsed.AlternateRange = req.AlternatePackage.ID, strings.TrimSpace(req.AlternatePackage.Range)
			}
			checked, err := parsed.Validate()
			if err != nil {
				w.fail(http.StatusBadRequest, hosted.OutcomeRefused, strings.TrimPrefix(err.Error(), nugetpackage.ErrInvalidDeprecation.Error()+": "))
				return
			}
			d = &checked
		}

		v, changed, err := e.Store.SetDeprecation(c.Request.Context(), reg.TenantID, reg.ID, id, version, d)
		switch {
		case errors.Is(err, nugetpackage.ErrNotFound):
			w.fail(http.StatusNotFound, hosted.OutcomeRefused, "no such package version")
			return
		case err != nil:
			slog.ErrorContext(c.Request.Context(), "nuget deprecation change failed", "id", id, "version", version, "err", err)
			w.fail(http.StatusInternalServerError, hosted.OutcomeFailed, "internal error")
			return
		}
		detail := "operation=" + strconv.Quote(op) + " changed=" + strconv.FormatBool(changed)
		if d != nil {
			detail += " reasons=" + strconv.Quote(strings.Join(d.Reasons, ","))
			if d.AlternateID != "" {
				detail += " alternate=" + strconv.Quote(auditText(d.AlternateID))
			}
		}
		e.report(c.Request.Context(), reg, w.principal, hosted.Event{
			Kind: hosted.EventChange, Action: audit.ActionHostedDeprecate, Name: id, Version: version,
			Outcome: hosted.OutcomeSuccess, Detail: detail,
		})
		c.JSON(http.StatusOK, deprecationResponse(id, v))
	}
}

func deprecationResponse(id string, v nugetpackage.Version) DeprecationResponse {
	out := DeprecationResponse{ID: nugetpackage.IDKey(id), Version: v.VersionKey}
	if d := v.Deprecation; d != nil {
		out.Deprecated, out.Reasons, out.Message = true, d.Reasons, d.Message
		if d.AlternateID != "" {
			out.AlternatePackage = &DeprecationAlternate{ID: d.AlternateID, Range: d.AlternateRange}
		}
	}
	return out
}
