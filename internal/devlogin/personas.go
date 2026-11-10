package devlogin

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/session"
)

// PersonaEmailSuffix marks a seeded persona user. The switch endpoint
// refuses any user whose email doesn't carry it (the fixed dev login user
// aside), so a devlogin build pointed at a database with real users can't
// sign in as one of them.
const PersonaEmailSuffix = "@persona.kurra.local"

// Persona is one user's membership in one tenant — a role to sign in as.
type Persona struct {
	UserID     string `json:"user_id"`
	Email      string `json:"email"`
	TenantID   string `json:"tenant_id"`
	TenantSlug string `json:"tenant_slug"`
	TenantName string `json:"tenant_name"`
	OrgName    string `json:"org_name"`
	RoleName   string `json:"role_name"`
	IsSystem   bool   `json:"is_system"`
	// OrgRole is the user's enterprise org-level role in the tenant's
	// organization; empty when they have none or the table doesn't exist.
	OrgRole string `json:"org_role,omitempty"`
}

// PersonaStore lists the personas available to switch to. It is queried
// per request, so a role seeded after startup shows up without a restart.
type PersonaStore interface {
	ListPersonas(ctx context.Context) ([]Persona, error)
}

// PersonasHandler lists the available personas.
func (h *Handler) PersonasHandler() gin.HandlerFunc {
	return func(c *gin.Context) {
		personas, err := h.Personas.ListPersonas(c.Request.Context())
		if err != nil {
			api.WriteInternalError(c, err, "devlogin: list personas")
			return
		}
		if personas == nil {
			personas = []Persona{}
		}
		c.JSON(http.StatusOK, gin.H{"data": personas})
	}
}

type switchRequest struct {
	UserID   string `json:"user_id"`
	TenantID string `json:"tenant_id"`
}

// SwitchHandler signs the caller in as the persona named by user_id and
// tenant_id, ending the session it arrived with, if any.
func (h *Handler) SwitchHandler() gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, span := h.tracer().Start(c.Request.Context(), "devlogin.switch")
		defer span.End()

		var req switchRequest
		err := api.BindJSONErr(c, &req)
		if errors.Is(err, api.ErrBodyTooLarge) {
			api.WriteError(c, http.StatusRequestEntityTooLarge, api.CodeBadRequest, api.ErrBodyTooLarge.Error())
			return
		}
		if err != nil || req.UserID == "" || req.TenantID == "" {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, "user_id and tenant_id are required")
			return
		}

		personas, err := h.Personas.ListPersonas(ctx)
		if err != nil {
			api.WriteInternalError(c, err, "devlogin: list personas")
			return
		}
		found := false
		for _, p := range personas {
			if p.UserID == req.UserID && p.TenantID == req.TenantID {
				found = true
				break
			}
		}
		if !found {
			api.WriteError(c, http.StatusNotFound, api.CodeNotFound, "no such persona")
			return
		}

		if cookie, err := c.Cookie(session.CookieName); err == nil && cookie != "" {
			if err := h.Sessions.Revoke(ctx, cookie); err != nil {
				slog.WarnContext(ctx, "devlogin: revoke previous session failed", "err", err)
			}
		}

		if !h.issueSession(c, span, req.UserID, req.TenantID, "dev_persona_switch") {
			return
		}
		c.JSON(http.StatusOK, gin.H{"ok": true})
	}
}
