package nugethosted

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/nugetpackage"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
)

// Operations of the write routes, as the audit lines name them.
const (
	opPush      = "push"
	opUnlist    = "unlist"
	opRelist    = "relist"
	opSymbols   = "push symbols"
	opDeprecate = "deprecate"
	opUndeprec  = "undeprecate"
)

// writeCall is one write request: it answers in plain text, which is what the
// nuget and dotnet clients print, and audits every refusal, so no attempt goes
// unrecorded.
type writeCall struct {
	h         *Handler
	c         *gin.Context
	reg       registries.Registry
	principal auth.Principal
	op        string
	// name and version are what the request named, once they have been read.
	name, version string
	// admin answers in the admin API's JSON error envelope instead of plain
	// text.
	admin bool
}

func (e *Handler) newWrite(c *gin.Context, op, name, version string) *writeCall {
	return &writeCall{h: e, c: c, reg: api.RegistryFrom(c), principal: api.PrincipalFrom(c), op: op, name: name, version: version}
}

// fail answers with the error and audits the attempt as having changed
// nothing.
func (w *writeCall) fail(status int, outcome, message string) {
	if w.admin {
		api.WriteError(w.c, status, adminErrorCode(status), message)
	} else {
		w.c.String(status, message)
	}
	w.audit(status, outcome, message)
}

// adminErrorCode is the admin API's error code for an HTTP status.
func adminErrorCode(status int) string {
	switch status {
	case http.StatusBadRequest:
		return api.CodeBadRequest
	case http.StatusForbidden:
		return api.CodeForbidden
	case http.StatusNotFound:
		return api.CodeNotFound
	case http.StatusConflict:
		return api.CodeConflict
	case http.StatusUnprocessableEntity:
		return api.CodeValidationError
	}
	return api.CodeInternalError
}

// audit records a refused or failed attempt.
func (w *writeCall) audit(status int, outcome, reason string) {
	w.h.report(w.c.Request.Context(), w.reg, w.principal, hosted.Event{
		Kind:    hosted.EventRefused,
		Name:    w.name,
		Version: w.version,
		Outcome: outcome,
		Detail:  "operation=" + strconv.Quote(w.op) + " status=" + strconv.Itoa(status) + " reason=" + strconv.Quote(auditText(reason)),
	})
}

// requirePublishPermission answers 403 unless the token may publish: unlist,
// relist and deprecation change what a registry shows like a push does.
func (w *writeCall) requirePublishPermission() bool {
	if api.HasPermission(w.principal, rbac.PermissionNuGetPublish) {
		return true
	}
	w.fail(http.StatusForbidden, hosted.OutcomeRefused, "this token lacks the "+string(rbac.PermissionNuGetPublish)+" permission")
	return false
}

// requireHostedLicensed answers 403 (a plain-text body, which is what the
// nuget client prints) when the organization lacks the hosted-registry
// entitlement. Called only for pushes: reads, unlist, relist and deprecation
// stay available after a license lapses.
func (w *writeCall) requireHostedLicensed() bool {
	licensed, err := w.h.Entitlement.HasFeature(w.c.Request.Context(), w.principal.OrganizationID, entitlement.FeatureHostedRegistry)
	if err != nil {
		slog.WarnContext(w.c.Request.Context(), "nuget entitlement lookup failed", "err", err)
		w.fail(http.StatusInternalServerError, hosted.OutcomeFailed, "entitlement lookup failed")
		return false
	}
	if !licensed {
		w.fail(http.StatusForbidden, hosted.OutcomeRefused, "hosted NuGet publishing is not licensed for this organization")
		return false
	}
	return true
}

// HandleDelete serves `nuget delete`/`dotnet nuget delete` — DELETE
// /nuget/{slug}/v3/push/{id}/{version}. As on nuget.org it unlists the
// version: it stays in the flat container and downloadable by exact version,
// so restore and lock files keep working, but leaves search and is marked
// unlisted in registration. It is a flag, not a removal: reversible with a
// relist, never tombstoned or purged, and not gated on the hosted-registry
// license. Removing a version for good is an administrator's call.
//
// @Summary		nuget delete (unlist)
// @Description	Unlists the version: still downloadable by exact version and listed in the
// @Description	flat container, but marked unlisted in registration and left out of search
// @Description	and autocomplete. The id and version are matched as NuGet matches them, so
// @Description	the client's spelling does not matter. Unlisting a version that is unlisted
// @Description	answers 204 and changes nothing. It is not a removal: it is reversible with a
// @Description	relist and nothing is deleted or purged. Needs the nuget:publish permission and
// @Description	is not gated by the license; a mirror answers 405. Every attempt is audited.
// @Description	https://learn.microsoft.com/nuget/api/package-publish-resource#delete-a-package
// @Tags			nuget
// @Security		BearerAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			id		path	string	true	"Package ID"
// @Param			version	path	string	true	"Version to unlist"
// @Success		204	{string}	string	"unlisted"
// @Failure		403	{string}	string	"missing the nuget:publish permission"
// @Failure		404	{string}	string	"unknown registry, package or version"
// @Failure		405	{string}	string	"the registry is a mirror"
// @Router			/nuget/{slug}/v3/push/{id}/{version} [delete]
func (e *Handler) HandleDelete(c *gin.Context) {
	e.setListed(c, false)
}

// HandleRelist serves the relist call — POST
// /nuget/{slug}/v3/push/{id}/{version}.
//
// @Summary		nuget relist
// @Description	Lists a version again. Succeeds when the version is already listed. Needs the
// @Description	nuget:publish permission and is not gated by the license; a mirror answers
// @Description	405. Every attempt is audited.
// @Description	https://learn.microsoft.com/nuget/api/package-publish-resource#relist-a-package
// @Tags			nuget
// @Security		BearerAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			id		path	string	true	"Package ID"
// @Param			version	path	string	true	"Version to list"
// @Success		200	{string}	string	"listed"
// @Failure		403	{string}	string	"missing the nuget:publish permission"
// @Failure		404	{string}	string	"unknown registry, package or version"
// @Failure		405	{string}	string	"the registry is a mirror"
// @Router			/nuget/{slug}/v3/push/{id}/{version} [post]
func (e *Handler) HandleRelist(c *gin.Context) {
	e.setListed(c, true)
}

func (e *Handler) setListed(c *gin.Context, listed bool) {
	op, action := opUnlist, audit.ActionHostedUnlist
	if listed {
		op, action = opRelist, audit.ActionHostedRelist
	}
	id, version := c.Param("id"), c.Param("version")
	w := e.newWrite(c, op, id, version)
	if !w.requirePublishPermission() {
		return
	}
	_, changed, err := e.Store.SetListed(c.Request.Context(), w.reg.TenantID, w.reg.ID, id, version, listed)
	switch {
	case errors.Is(err, nugetpackage.ErrNotFound):
		w.fail(http.StatusNotFound, hosted.OutcomeRefused, "no such package version")
		return
	case err != nil:
		slog.WarnContext(c.Request.Context(), "nuget list change failed", "id", id, "version", version, "listed", listed, "err", err)
		w.fail(http.StatusBadGateway, hosted.OutcomeFailed, op+" failed")
		return
	}
	e.report(c.Request.Context(), w.reg, w.principal, hosted.Event{
		Kind: hosted.EventChange, Action: action, Name: id, Version: version,
		Outcome: hosted.OutcomeSuccess, Detail: "changed=" + strconv.FormatBool(changed),
	})
	if listed {
		c.String(http.StatusOK, "listed")
		return
	}
	c.Status(http.StatusNoContent)
	c.Writer.WriteHeaderNow()
}

// ServeUnsupported answers a method the registry's routes do not have: 405
// with Allow, changing nothing, and the refused attempt is audited. The
// protocol's documents are read-only; packages are pushed to /v3/push.
func (e *Handler) ServeUnsupported(c *gin.Context, reg registries.Registry) {
	allow, message := "GET, HEAD", "this route is read-only; packages are pushed to the push resource named in the service index"
	if route := c.FullPath(); strings.Contains(route, "/v3/push") {
		if strings.Contains(route, ":id") {
			allow, message = "DELETE, POST", "a version takes DELETE (unlist) or POST (relist) here"
		} else {
			allow, message = "PUT", "packages are pushed with PUT"
		}
	}
	c.Header("Allow", allow)
	w := &writeCall{h: e, c: c, reg: reg, principal: api.PrincipalFrom(c), op: c.Request.Method + " " + auditText(c.Request.URL.Path)}
	w.fail(http.StatusMethodNotAllowed, hosted.OutcomeUnsupported, message)
}
