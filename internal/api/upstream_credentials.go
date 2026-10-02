package api

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

type createUpstreamCredentialRequest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Scheme      string `json:"scheme"` // "basic" | "bearer" | "raw"
	Username    string `json:"username"`
	Secret      string `json:"secret"`
} //@name CreateUpstreamCredentialRequest

// updateUpstreamCredentialRequest changes only the fields present. The
// secret is write-only, so a rotation is a PATCH that carries a new one.
type updateUpstreamCredentialRequest struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
	Scheme      *string `json:"scheme"`
	Username    *string `json:"username"`
	Secret      *string `json:"secret"`
} //@name UpdateUpstreamCredentialRequest

// writeUpstreamCredentialError maps the store's sentinel errors to the
// admin API's shared error shapes.
func writeUpstreamCredentialError(c *gin.Context, err error, what string) {
	var invalid *upstreamcred.InvalidError
	var inUse *upstreamcred.InUseError
	switch {
	case errors.As(err, &invalid):
		WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, invalid.Field+" "+invalid.Message,
			FieldError{Field: invalid.Field, Message: invalid.Message})
	case errors.Is(err, upstreamcred.ErrNotFound):
		WriteError(c, http.StatusNotFound, CodeNotFound, "upstream credential not found")
	case errors.Is(err, upstreamcred.ErrNameTaken):
		WriteError(c, http.StatusConflict, CodeConflict, "an upstream credential with this name already exists",
			FieldError{Field: "name", Message: "already in use"})
	case errors.As(err, &inUse):
		details := make([]FieldError, len(inUse.RegistryIDs))
		for i, id := range inUse.RegistryIDs {
			details[i] = FieldError{Field: "registry_id", Message: id}
		}
		WriteError(c, http.StatusConflict, CodeConflict,
			"upstream credential is still referenced by registries; detach it from them first", details...)
	default:
		WriteInternalError(c, err, what)
	}
}

func recordUpstreamCredentialAudit(c *gin.Context, deps Deps, action, tenantID, detail string) {
	if deps.Audit == nil {
		return
	}
	event := newAuditEvent(c, action)
	event.TenantID = tenantID
	event.Detail = detail
	if err := deps.Audit.Record(c.Request.Context(), event); err != nil {
		slog.WarnContext(c.Request.Context(), "audit record failed", "err", err)
	}
}

// createUpstreamCredentialHandler creates a named upstream credential that
// mirror registries can reference.
//
// @Summary		Create an upstream credential
// @Description	Requires the `credentials:write` permission on `tenant_id`. The secret is
// @Description	write-only: never echoed back, here or by any other endpoint.
// @Tags			upstream-credentials
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string								true	"Tenant ID"
// @Param			body		body	createUpstreamCredentialRequest	true	"Credential"
// @Success		201	{object}	upstreamcred.Credential
// @Failure		400	{object}	ErrorEnvelope	"bad_request: malformed body"
// @Failure		403	{object}	ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		409	{object}	ErrorEnvelope	"conflict: name already in use"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: bad name/scheme, or missing username/secret"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/upstream-credentials [post]
func createUpstreamCredentialHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		var req createUpstreamCredentialRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid request body")
			return
		}
		req.Name = strings.TrimSpace(req.Name)

		cred, err := deps.UpstreamCredentials.Create(c.Request.Context(), tenantID, upstreamcred.New{
			Name: req.Name, Description: req.Description, Scheme: req.Scheme,
			Username: req.Username, Secret: req.Secret,
		})
		if err != nil {
			writeUpstreamCredentialError(c, err, "create upstream credential")
			return
		}
		recordUpstreamCredentialAudit(c, deps, audit.ActionUpstreamCredentialCreate, tenantID,
			"credential_id="+cred.ID+" name="+strconv.Quote(cred.Name)+" scheme="+cred.Scheme)
		c.JSON(http.StatusCreated, cred)
	}
}

// listUpstreamCredentialsHandler lists a tenant's upstream credentials.
//
// @Summary		List upstream credentials
// @Description	Requires the `credentials:read` permission on `tenant_id`. Secrets are never included.
// @Tags			upstream-credentials
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			cursor		query	string	false	"Opaque pagination cursor from a prior response's meta.next_cursor"
// @Param			limit		query	int		false	"Page size (default 50, max 200)"
// @Success		200	{object}	object{data=[]upstreamcred.Credential,meta=paginationMeta}
// @Failure		400	{object}	ErrorEnvelope	"bad_request: invalid cursor"
// @Failure		403	{object}	ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/upstream-credentials [get]
func listUpstreamCredentialsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		limit, _ := strconv.Atoi(c.Query("limit"))
		page, err := deps.UpstreamCredentials.List(c.Request.Context(), tenantID,
			upstreamcred.ListFilter{Cursor: c.Query("cursor"), Limit: limit})
		if errors.Is(err, pagination.ErrInvalidCursor) {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid cursor")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "list upstream credentials")
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"data": page.Records,
			"meta": paginationMeta{NextCursor: page.NextCursor, HasMore: page.HasMore},
		})
	}
}

// getUpstreamCredentialHandler returns one upstream credential's metadata.
//
// @Summary		Get an upstream credential
// @Description	Requires the `credentials:read` permission on `tenant_id`. The secret is never included.
// @Tags			upstream-credentials
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id				path	string	true	"Tenant ID"
// @Param			upstream_credential_id	path	string	true	"Upstream credential ID"
// @Success		200	{object}	upstreamcred.Credential
// @Failure		403	{object}	ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	ErrorEnvelope	"not_found"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/upstream-credentials/{upstream_credential_id} [get]
func getUpstreamCredentialHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		cred, err := deps.UpstreamCredentials.Get(c.Request.Context(), tenantID, c.Param("upstream_credential_id"))
		if err != nil {
			writeUpstreamCredentialError(c, err, "get upstream credential")
			return
		}
		c.JSON(http.StatusOK, cred)
	}
}

// updateUpstreamCredentialHandler renames a credential or rotates its secret.
//
// @Summary		Update an upstream credential
// @Description	Requires the `credentials:write` permission on `tenant_id`. Only the fields present
// @Description	change; send `secret` to rotate it. Registries referencing the credential pick up the
// @Description	new secret on their next upstream fetch.
// @Tags			upstream-credentials
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id				path	string								true	"Tenant ID"
// @Param			upstream_credential_id	path	string								true	"Upstream credential ID"
// @Param			body					body	updateUpstreamCredentialRequest	true	"Fields to change"
// @Success		200	{object}	upstreamcred.Credential
// @Failure		400	{object}	ErrorEnvelope	"bad_request: malformed body"
// @Failure		403	{object}	ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	ErrorEnvelope	"not_found"
// @Failure		409	{object}	ErrorEnvelope	"conflict: name already in use"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: no fields given, or an invalid value"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/upstream-credentials/{upstream_credential_id} [patch]
func updateUpstreamCredentialHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		var req updateUpstreamCredentialRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid request body")
			return
		}
		if req.Name == nil && req.Description == nil && req.Scheme == nil && req.Username == nil && req.Secret == nil {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "no fields to update",
				FieldError{Field: "body", Message: "must contain at least one field to change"})
			return
		}
		if req.Name != nil {
			trimmed := strings.TrimSpace(*req.Name)
			req.Name = &trimmed
		}

		id := c.Param("upstream_credential_id")
		cred, err := deps.UpstreamCredentials.Update(c.Request.Context(), tenantID, id, upstreamcred.Update{
			Name: req.Name, Description: req.Description, Scheme: req.Scheme,
			Username: req.Username, Secret: req.Secret,
		})
		if err != nil {
			writeUpstreamCredentialError(c, err, "update upstream credential")
			return
		}
		detail := "credential_id=" + cred.ID + " name=" + strconv.Quote(cred.Name) + " scheme=" + cred.Scheme
		if req.Secret != nil {
			detail += " secret_rotated=true"
		}
		recordUpstreamCredentialAudit(c, deps, audit.ActionUpstreamCredentialUpdate, tenantID, detail)
		c.JSON(http.StatusOK, cred)
	}
}

// deleteUpstreamCredentialHandler removes an upstream credential nothing
// references.
//
// @Summary		Delete an upstream credential
// @Description	Requires the `credentials:write` permission on `tenant_id`. Refused with 409 while any
// @Description	registry references the credential; the response lists their ids in `details`
// @Description	(`field: "registry_id"`).
// @Tags			upstream-credentials
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id				path	string	true	"Tenant ID"
// @Param			upstream_credential_id	path	string	true	"Upstream credential ID"
// @Success		204	"no body"
// @Failure		403	{object}	ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	ErrorEnvelope	"not_found"
// @Failure		409	{object}	ErrorEnvelope	"conflict: still referenced by registries"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/upstream-credentials/{upstream_credential_id} [delete]
func deleteUpstreamCredentialHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		id := c.Param("upstream_credential_id")
		if err := deps.UpstreamCredentials.Delete(c.Request.Context(), tenantID, id); err != nil {
			writeUpstreamCredentialError(c, err, "delete upstream credential")
			return
		}
		recordUpstreamCredentialAudit(c, deps, audit.ActionUpstreamCredentialDelete, tenantID, "credential_id="+id)
		c.AbortWithStatus(http.StatusNoContent)
	}
}
