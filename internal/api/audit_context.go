package api

import (
	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
)

// newAuditEvent builds an audit.Event pre-filled with everything every
// event from this package should carry — actor, the caller's current
// tenant, and request-origin context (source IP, user agent) — so a
// handler can't forget them. A handler still sets Action always, and
// Detail/Artifact/OrganizationID/a different TenantID as needed; this
// exists so every call site starts from the same baseline instead of each
// author re-deriving PrincipalFrom(c)/ClientIP()/UserAgent() by hand,
// which is how TenantID or actor context has gone missing from an event
// before. See audit.Event.Metadata's own doc for why request context
// belongs there rather than as new dedicated columns.
//
// The actor is Principal.Actor(): the user, else the service principal
// (auth.ServicePrincipalActorPrefix plus its id, also in Metadata), else the
// unattributed token's id.
func newAuditEvent(c *gin.Context, action string) audit.Event {
	p := PrincipalFrom(c)
	event := audit.Event{
		Actor:    p.Actor(),
		Action:   action,
		TenantID: p.TenantID,
		Metadata: map[string]any{
			"ip":         c.ClientIP(),
			"user_agent": c.Request.UserAgent(),
		},
	}
	if p.ServicePrincipalID != "" {
		event.Metadata["service_principal_id"] = p.ServicePrincipalID
	}
	return event
}
