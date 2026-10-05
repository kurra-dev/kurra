package api

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/tombstones"
)

// listTombstonesHandler lists a registry's tombstones.
//
// @Summary		List a registry's tombstones
// @Description	Requires the `registries:read` permission on `tenant_id`, like reading the registry. A
// @Description	tombstone is the permanent record that a name and version were removed: the registry
// @Description	refuses to publish that version again. `name_key` and `version_key` are the
// @Description	ecosystem's canonical forms (for example PyPI `1.0` and `1.0.0` are both `1`), so
// @Description	another spelling of the same release is the same tombstone. `kind` is `removed` while
// @Description	the version can still be restored, `purged` once its content is gone; a purged
// @Description	tombstone is never cleared. Works for removed registries and whatever the license state.
// @Tags			registries
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Param			kind		query	string	false	"Only this kind"	Enums(removed, purged)
// @Param			name		query	string	false	"Only this package (any spelling)"
// @Param			cursor		query	string	false	"Opaque pagination cursor from a prior response's meta.next_cursor"
// @Param			limit		query	int		false	"Page size (default 50, max 200)"
// @Success		200	{object}	object{data=[]tombstones.Tombstone,meta=paginationMeta}
// @Failure		400	{object}	ErrorEnvelope	"bad_request: invalid cursor"
// @Failure		403	{object}	ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	ErrorEnvelope	"not_found"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: invalid kind"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/tombstones [get]
func listTombstonesHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		ctx := c.Request.Context()
		reg, err := deps.Registries.GetAny(ctx, tenantID, c.Param("registry_id"))
		if err != nil {
			writeRegistryError(c, err, "list tombstones")
			return
		}
		filter := tombstones.Filter{
			Kind:   tombstones.Kind(c.Query("kind")),
			Name:   c.Query("name"),
			Cursor: c.Query("cursor"),
		}
		if filter.Kind != "" && !filter.Kind.Valid() {
			validationFailure(c, "kind", "must be removed or purged")
			return
		}
		filter.Limit, _ = strconv.Atoi(c.Query("limit"))
		page, err := deps.Tombstones.List(ctx, tenantID, reg.ID, filter)
		switch {
		case errors.Is(err, pagination.ErrInvalidCursor):
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid cursor")
			return
		case errors.Is(err, tombstones.ErrNotFound):
			WriteError(c, http.StatusNotFound, CodeNotFound, "registry not found")
			return
		case err != nil:
			WriteInternalError(c, err, "list tombstones")
			return
		}
		records := page.Records
		if records == nil {
			records = []tombstones.Tombstone{}
		}
		c.JSON(http.StatusOK, gin.H{
			"data": records,
			"meta": paginationMeta{NextCursor: page.NextCursor, HasMore: page.HasMore},
		})
	}
}
