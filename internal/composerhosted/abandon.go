package composerhosted

import (
	"errors"
	"net/http"
	"strconv"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/composerpackage"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/rbac"
)

// AbandonRequest is the optional body of an abandon.
type AbandonRequest struct {
	// Replacement is the package Composer tells users to use instead, as a
	// lowercase vendor/name. Empty marks the package abandoned with no
	// replacement.
	Replacement string `json:"replacement,omitempty"`
} //@name ComposerAbandonRequest

// AbandonResponse is the package's flag after an abandon or its removal.
type AbandonResponse struct {
	Name        string `json:"name"`
	Abandoned   bool   `json:"abandoned"`
	Replacement string `json:"replacement,omitempty"`
} //@name ComposerAbandonResponse

// abandonHandler marks a package abandoned: Composer's one client convention
// for steering users away from a package. Every version entry of the package
// carries "abandoned" (true, or the replacement's name), and `composer install`
// and `composer update` warn about it. It is a flag, not a removal: the
// versions stay listed and downloadable, nothing is tombstoned or purged, the
// flag is reversible, and it is not gated on the hosted-registry license.
//
// @Summary		Mark a package of a hosted Composer registry abandoned
// @Description	Requires the `composer:publish` permission on `tenant_id`. Sets Composer's
// @Description	abandoned flag on the package: every version entry in its p2 documents carries
// @Description	`abandoned` (true, or the replacement package's name) and Composer warns anyone who
// @Description	installs it. https://getcomposer.org/doc/04-schema.md#abandoned
// @Description	It is not a removal: the versions stay listed and downloadable, nothing is
// @Description	tombstoned and the flag is reversible (DELETE). Setting the flag it already has
// @Description	changes nothing. Every attempt is audited. Not gated on the hosted-registry license.
// @Tags			publish
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string			true	"Tenant ID"
// @Param			registry_id	path	string			true	"Hosted Composer registry ID"
// @Param			vendor		path	string			true	"Vendor"
// @Param			name		path	string			true	"Package name"
// @Param			body		body	AbandonRequest	false	"Optional replacement"
// @Success		200	{object}	AbandonResponse
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: malformed body or replacement"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or missing the composer:publish permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: unknown registry or package"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the registry is a mirror"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/composer-packages/{vendor}/{name}/abandoned [put]
func (e *Handler) abandonHandler(regs RegistryLookup) gin.HandlerFunc {
	return e.setAbandoned(regs, true)
}

// unabandonHandler clears the abandoned flag.
//
// @Summary		Clear the abandoned flag of a package of a hosted Composer registry
// @Description	Requires the `composer:publish` permission on `tenant_id`. Clears
// @Description	Composer's abandoned flag and its replacement; clearing a flag that is not set
// @Description	changes nothing. Every attempt is audited. Not gated on the hosted-registry license.
// @Tags			publish
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Hosted Composer registry ID"
// @Param			vendor		path	string	true	"Vendor"
// @Param			name		path	string	true	"Package name"
// @Success		200	{object}	AbandonResponse
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or missing the composer:publish permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: unknown registry or package"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the registry is a mirror"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/composer-packages/{vendor}/{name}/abandoned [delete]
func (e *Handler) unabandonHandler(regs RegistryLookup) gin.HandlerFunc {
	return e.setAbandoned(regs, false)
}

func (e *Handler) setAbandoned(regs RegistryLookup, abandon bool) gin.HandlerFunc {
	operation := "unabandon"
	if abandon {
		operation = "abandon"
	}
	return func(c *gin.Context) {
		reg, ok := hostedComposerRegistry(c, regs, false)
		if !ok {
			return
		}
		principal := api.PrincipalFrom(c)
		u := &uploadCall{h: e, c: c, reg: reg, principal: principal, operation: operation}
		vendor, name := c.Param("vendor"), c.Param("name")
		u.name = auditText(vendor + "/" + name)
		if !api.HasPermission(principal, rbac.PermissionComposerPublish) {
			u.refuse(http.StatusForbidden, api.CodeForbidden, hosted.OutcomeRefused, "this token lacks the "+string(rbac.PermissionComposerPublish)+" permission")
			return
		}
		if _, _, err := composerpackage.ParseName(vendor + "/" + name); err != nil {
			u.refuse(http.StatusNotFound, api.CodeNotFound, hosted.OutcomeRefused, "no such package")
			return
		}

		var req AbandonRequest
		if abandon && c.Request.ContentLength != 0 {
			if err := api.BindJSONErr(c, &req); err != nil {
				if errors.Is(err, api.ErrBodyTooLarge) {
					u.refuse(http.StatusRequestEntityTooLarge, api.CodeBadRequest, hosted.OutcomeRefused, api.ErrBodyTooLarge.Error())
					return
				}
				u.invalid("invalid request body")
				return
			}
			if req.Replacement != "" {
				if _, _, err := composerpackage.ParseName(req.Replacement); err != nil || !utf8.ValidString(req.Replacement) {
					u.invalid("replacement must be a lowercase vendor/name package name")
					return
				}
			}
		}

		pkg, changed, err := e.Store.SetAbandoned(c.Request.Context(), reg.TenantID, reg.ID, vendor, name, abandon, req.Replacement)
		if errors.Is(err, composerpackage.ErrNotFound) {
			u.refuse(http.StatusNotFound, api.CodeNotFound, hosted.OutcomeRefused, "no such package")
			return
		}
		if err != nil {
			u.failed(err, "set composer package abandoned flag")
			return
		}
		e.report(c.Request.Context(), reg, principal, hosted.Event{
			Kind: hosted.EventChange, Action: audit.ActionHostedDeprecate, Name: vendor + "/" + name,
			Outcome: hosted.OutcomeSuccess,
			Detail:  "operation=" + strconv.Quote(operation) + " replacement=" + strconv.Quote(pkg.Replacement) + " changed=" + strconv.FormatBool(changed),
		})
		c.JSON(http.StatusOK, AbandonResponse{Name: vendor + "/" + name, Abandoned: pkg.Abandoned, Replacement: pkg.Replacement})
	}
}
