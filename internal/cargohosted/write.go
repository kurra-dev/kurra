package cargohosted

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/cargopackage"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/rbac"
)

// HandleYank serves `cargo yank` — DELETE
// /cargo/{slug}/api/v1/crates/{crate}/{version}/yank.
//
// @Summary		cargo yank
// @Description	Marks a version yanked: it stays downloadable and listed in the index with
// @Description	yanked set, so existing lockfiles keep building and new resolution skips it.
// @Description	Reversible with unyank, never removed or purged, and not gated by the license.
// @Description	Needs the cargo:delete permission. Yanking a yanked version answers ok. A version
// @Description	an administrator removed answers 404.
// @Description	https://doc.rust-lang.org/cargo/reference/registry-web-api.html#yank
// @Tags			cargo
// @Security		BearerAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			crate	path	string	true	"Crate name"
// @Param			version	path	string	true	"Semver version"
// @Success		200	{object}	object	"{ok: true}"
// @Failure		403	{object}	object	"{errors: [{detail}]}: missing the cargo:delete permission"
// @Failure		404	{object}	object	"{errors: [{detail}]}: unknown registry or version"
// @Failure		405	{object}	object	"{errors: [{detail}]}: the registry is a mirror"
// @Router			/cargo/{slug}/api/v1/crates/{crate}/{version}/yank [delete]
func (e *Handler) HandleYank(c *gin.Context, crate, version string) {
	e.setYanked(c, crate, version, true)
}

// HandleUnyank serves `cargo yank --undo` — PUT
// /cargo/{slug}/api/v1/crates/{crate}/{version}/unyank.
//
// @Summary		cargo unyank
// @Description	Clears a version's yanked flag. Needs the cargo:delete permission and is not
// @Description	gated by the license. A version an administrator removed answers 404.
// @Description	https://doc.rust-lang.org/cargo/reference/registry-web-api.html#unyank
// @Tags			cargo
// @Security		BearerAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			crate	path	string	true	"Crate name"
// @Param			version	path	string	true	"Semver version"
// @Success		200	{object}	object	"{ok: true}"
// @Failure		403	{object}	object	"{errors: [{detail}]}: missing the cargo:delete permission"
// @Failure		404	{object}	object	"{errors: [{detail}]}: unknown registry or version"
// @Failure		405	{object}	object	"{errors: [{detail}]}: the registry is a mirror"
// @Router			/cargo/{slug}/api/v1/crates/{crate}/{version}/unyank [put]
func (e *Handler) HandleUnyank(c *gin.Context, crate, version string) {
	e.setYanked(c, crate, version, false)
}

func (e *Handler) setYanked(c *gin.Context, crate, version string, yanked bool) {
	op, action := opUnyank, audit.ActionHostedUnyank
	if yanked {
		op, action = opYank, audit.ActionHostedYank
	}
	w := e.newWrite(c, op, crate, version)
	if !w.requirePermission(rbac.PermissionCargoDelete) {
		return
	}
	_, changed, err := e.Store.SetYanked(c.Request.Context(), w.reg.TenantID, w.reg.ID, crate, version, yanked)
	switch {
	case errors.Is(err, cargopackage.ErrRemoved):
		w.fail(http.StatusNotFound, hosted.OutcomeRefused, "crate version `"+version+"` was removed by an administrator")
		return
	case errors.Is(err, cargopackage.ErrNotFound):
		w.fail(http.StatusNotFound, hosted.OutcomeRefused, "no such published version")
		return
	case err != nil:
		slog.WarnContext(c.Request.Context(), "cargo yank/unyank failed", "crate", crate, "version", version, "yanked", yanked, "err", err)
		w.fail(http.StatusBadGateway, hosted.OutcomeFailed, op+" failed")
		return
	}
	e.report(c.Request.Context(), w.reg, w.principal, hosted.Event{
		Kind: hosted.EventChange, Action: action, Name: crate, Version: version,
		Outcome: hosted.OutcomeSuccess, Detail: "changed=" + strconv.FormatBool(changed),
	})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// HandleOwnersGet serves `cargo owner --list` — GET
// /cargo/{slug}/api/v1/crates/{crate}/owners. kurra has no per-crate
// ownership model of its own (its RBAC already governs who may publish at
// all), so this reports the calling principal's tenant as the crate's sole
// owner, for a crate the registry has.
//
// @Summary		cargo owner --list
// @Description	https://doc.rust-lang.org/cargo/reference/registry-web-api.html#owners-list
// @Tags			cargo
// @Security		BearerAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			crate	path	string	true	"Crate name"
// @Success		200	{object}	object	"{users: [{id, login, name}]}"
// @Failure		404	{object}	object	"{errors: [{detail}]}: unknown registry or crate"
// @Router			/cargo/{slug}/api/v1/crates/{crate}/owners [get]
func (e *Handler) HandleOwnersGet(c *gin.Context, crate string) {
	reg := api.RegistryFrom(c)
	if _, err := e.Store.GetPackage(c.Request.Context(), reg.TenantID, reg.ID, crate); err != nil {
		if errors.Is(err, cargopackage.ErrNotFound) {
			cargoError(c, http.StatusNotFound, "crate not found")
			return
		}
		lookupFailed(c, "owners "+crate, err)
		return
	}
	tenantID := api.PrincipalFrom(c).TenantID
	c.JSON(http.StatusOK, gin.H{"users": []gin.H{
		{"id": 1, "login": tenantID, "name": "Tenant " + tenantID},
	}})
}

// HandleOwnersMutate serves `cargo owner --add`/`--remove` — PUT/DELETE
// /cargo/{slug}/api/v1/crates/{crate}/owners. Ownership is not modeled apart
// from kurra's RBAC, so the call is refused with 501 and changes nothing.
//
// @Summary		cargo owner --add / --remove
// @Description	Not supported: who may publish is managed with kurra's roles, not per crate.
// @Description	Answers 501 and changes nothing.
// @Tags			cargo
// @Security		BearerAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			crate	path	string	true	"Crate name"
// @Failure		403	{object}	object	"{errors: [{detail}]}: missing the cargo:publish permission"
// @Failure		501	{object}	object	"{errors: [{detail}]}: owners are managed in kurra RBAC"
// @Router			/cargo/{slug}/api/v1/crates/{crate}/owners [put]
func (e *Handler) HandleOwnersMutate(c *gin.Context, crate string) {
	w := e.newWrite(c, opOwners, crate, "")
	if !w.requirePermission(rbac.PermissionCargoPublish) {
		return
	}
	w.fail(http.StatusNotImplemented, hosted.OutcomeUnsupported, "crate owners are managed in kurra's roles and permissions, not per crate")
}

// HandleSearch serves `cargo search` — GET /cargo/{slug}/api/v1/crates?q=.
// Hosted registries keep no search index, so it is answered 501.
//
// @Summary		cargo search
// @Description	Not supported on hosted registries: answers 501 in Cargo's error shape, which
// @Description	cargo prints. A mirror answers an empty result list.
// @Description	https://doc.rust-lang.org/cargo/reference/registry-web-api.html#search
// @Tags			cargo
// @Security		BearerAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			q		query	string	false	"Search terms"
// @Success		200	{object}	object	"{crates: [], meta: {total: 0}} on a mirror"
// @Failure		501	{object}	object	"{errors: [{detail}]}: search is not supported"
// @Router			/cargo/{slug}/api/v1/crates [get]
func (e *Handler) HandleSearch(c *gin.Context) {
	cargoError(c, http.StatusNotImplemented, "search is not supported by hosted registries; add the crate to Cargo.toml by name instead")
}
