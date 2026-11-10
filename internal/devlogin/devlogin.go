// Package devlogin implements a static-credential, dev-only login
// endpoint — POST /oauth/devlogin/login, username+password in, a
// kurra_session cookie out, no OAuth round-trip. It exists purely so
// Playwright (and other local e2e tooling) can authenticate against a
// real running kurra server; kurra's only human sign-in flow otherwise
// is internal/githubauth's real GitHub OAuth round-trip, which needs a
// registered OAuth App and isn't something e2e should fake around.
//
// It also serves a persona switcher for the web UI: GET
// /oauth/devlogin/personas lists the seeded persona users (one per
// role, per tenant) and POST /oauth/devlogin/switch signs in as one of
// them, so a developer can see the UI as each role. Only persona users
// (see PersonaEmailSuffix) can be switched to.
//
// This package is only ever compiled into a kurra binary built with
// `-tags devlogin` (see internal/app/devlogin_enabled.go; every other
// build uses devlogin_disabled.go, which does not import this package).
// A normal build (make build, make run,
// every production/SaaS artifact) never links this code in, so the
// static credential below is physically absent from it, not merely
// unreachable within it. Never import this package from anywhere that
// isn't itself gated behind the devlogin build tag.
package devlogin

import (
	"crypto/subtle"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	tracenoop "go.opentelemetry.io/otel/trace/noop"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/session"
)

// Username/Password are intentionally public, fixed, and only ever
// valid against a local dev database seeded with them (see
// cmd/devseed's dev-login user seeding) — the trust boundary is "a
// throwaway local Postgres a developer's own machine owns," same as
// deploy/kind/deps' own committed dev passwords.
const (
	Username = "dev@kurra.local"
	Password = "kurra-dev-local-only-never-use-in-prod" //nolint:gosec // dev-only fixture, not a real credential — see package doc
)

// Config is resolved once at startup (see internal/app/devlogin_enabled.go),
// not per request: UserID/TenantID name the single pre-seeded dev user
// this endpoint ever signs in as.
type Config struct {
	UserID             string
	TenantID           string
	SessionMaxLifetime time.Duration
	SessionIdleTimeout time.Duration
}

// Handler serves LoginHandler. Every field is required; there's no
// nil-means-disabled convenience here the way githubauth.Handler has —
// internal/app/devlogin_enabled.go either constructs a fully-wired Handler
// or returns a nil gin.HandlerFunc, never a half-built Handler.
type Handler struct {
	Sessions session.Store
	Personas PersonaStore
	Config   Config
	Audit    *audit.Logger
	Tracer   trace.Tracer
}

// RegisterRoutes mounts the dev-login routes on r.
func (h *Handler) RegisterRoutes(r gin.IRoutes) {
	r.POST("/oauth/devlogin/login", h.LoginHandler())
	r.GET("/oauth/devlogin/personas", h.PersonasHandler())
	r.POST("/oauth/devlogin/switch", h.SwitchHandler())
}

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// LoginHandler checks the submitted credentials against the fixed
// Username/Password above (constant-time, though the stakes of a timing
// side-channel here are approximately zero) and, on match, creates a
// real session for Config.UserID exactly the way githubauth.Handler's
// signIn does — same cookie name/flags, same session store.
func (h *Handler) LoginHandler() gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, span := h.tracer().Start(c.Request.Context(), "devlogin.login")
		defer span.End()

		var req loginRequest
		if !api.BindJSON(c, &req) {
			return
		}

		usernameOK := subtle.ConstantTimeCompare([]byte(req.Username), []byte(Username)) == 1
		passwordOK := subtle.ConstantTimeCompare([]byte(req.Password), []byte(Password)) == 1
		if !usernameOK || !passwordOK {
			if h.Audit != nil {
				event := audit.Event{
					Action: audit.ActionAuthFailure,
					Metadata: map[string]any{
						"method": "dev_login", "reason": "invalid_credentials",
						"ip": c.ClientIP(), "user_agent": c.Request.UserAgent(),
					},
				}
				if err := h.Audit.Record(ctx, event); err != nil {
					slog.WarnContext(ctx, "audit record failed", "err", err)
				}
			}
			api.WriteError(c, http.StatusUnauthorized, api.CodeUnauthorized, "invalid username or password")
			return
		}

		if !h.issueSession(c, span, h.Config.UserID, h.Config.TenantID, "dev_login") {
			return
		}
		c.JSON(http.StatusOK, gin.H{"ok": true})
	}
}

// issueSession creates a session for userID in tenantID and sets the
// cookie, writing the error response itself on failure. method names how the
// session was obtained in its audit event.
func (h *Handler) issueSession(c *gin.Context, span trace.Span, userID, tenantID, method string) bool {
	ctx := c.Request.Context()
	plaintext, sess, err := h.Sessions.Create(ctx, userID, tenantID,
		c.Request.UserAgent(), c.ClientIP(), h.Config.SessionMaxLifetime, h.Config.SessionIdleTimeout, time.Time{})
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		api.WriteInternalError(c, err, "devlogin: create session")
		return false
	}

	// Same cookie shape as githubauth.Handler.signIn: Secure always (no
	// http:// carve-out — local dev already serves over the self-signed
	// dev-TLS cert make run/make webnew-app-dev set up), HttpOnly,
	// SameSite=Lax.
	c.SetSameSite(http.SameSiteLaxMode)
	maxAge := int(time.Until(sess.ExpiresAt).Seconds())
	c.SetCookie(session.CookieName, plaintext, maxAge, "/", "", true, true)

	if h.Audit != nil {
		event := audit.Event{
			Actor: userID, Action: audit.ActionSessionCreate, TenantID: tenantID,
			Metadata: map[string]any{
				"method": method, "session_id": sess.ID,
				"ip": c.ClientIP(), "user_agent": c.Request.UserAgent(),
			},
		}
		if err := h.Audit.Record(ctx, event); err != nil {
			slog.WarnContext(ctx, "audit record failed", "err", err)
		}
	}
	return true
}

func (h *Handler) tracer() trace.Tracer {
	if h.Tracer != nil {
		return h.Tracer
	}
	return tracenoop.NewTracerProvider().Tracer("kurra/devlogin")
}
