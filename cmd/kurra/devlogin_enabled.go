//go:build devlogin

package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"
	"go.opentelemetry.io/otel/trace"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/devlogin"
	"github.com/kurra-dev/kurra/internal/session"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// newDevLoginExtension wires up the static-credential dev-only login
// endpoint — see internal/devlogin's package doc. Only exists in a
// binary built with `-tags devlogin` (make run DEVLOGIN=1); its twin,
// devlogin_disabled.go, is compiled into every other build (make run,
// make build, every production/SaaS artifact) and does not import
// internal/devlogin at all, so that package — and the static credential
// it hardcodes — is entirely absent from a normal build, not merely
// disabled within one.
//
// Resolves the same way resolveDefaultTenant (cmd/kurra/github_auth.go)
// does: the single tenant bootstrap()/cmd/devseed seeds, by its known
// "default" slug. Stays nil (logged, not fatal — same posture as
// newGitHubAuthExtension) if that tenant or its seeded dev user
// (cmd/devseed) don't exist yet, rather than failing the whole server
// over an e2e-only feature.
func newDevLoginExtension(ctx context.Context, database *bun.DB, sessions session.Store, tenancyStore tenancy.Store, auditLogger *audit.Logger, tp trace.TracerProvider, maxLifetime, idleTimeout time.Duration) func(gin.IRoutes) {
	if sessions == nil {
		slog.Error("devlogin build: no session store available — dev login stays disabled")
		return nil
	}
	tenant, err := tenancyStore.GetTenantBySlug(ctx, seededTenantSlug)
	if err != nil {
		slog.Error("devlogin build: seeded tenant not found — run `make devlogin-seed` first", "error", err)
		return nil
	}
	user, err := tenancyStore.GetUserByEmail(ctx, tenant.OrganizationID, devlogin.Username)
	if err != nil {
		slog.Error("devlogin build: dev login user not found — run `make devlogin-seed` first", "error", err)
		return nil
	}

	slog.Warn("DEV LOGIN BACKDOOR ENABLED — this binary accepts a static, publicly-known password and signs anyone in as any seeded persona user; never run it anywhere but a throwaway local dev environment",
		"username", devlogin.Username, "persona_suffix", devlogin.PersonaEmailSuffix, "tenant_id", tenant.ID)

	h := &devlogin.Handler{
		Sessions: sessions,
		Personas: devlogin.PGPersonaStore{DB: database},
		Config: devlogin.Config{
			UserID:             user.ID,
			TenantID:           tenant.ID,
			SessionMaxLifetime: maxLifetime,
			SessionIdleTimeout: idleTimeout,
		},
		Audit:  auditLogger,
		Tracer: tp.Tracer("kurra/devlogin"),
	}
	return h.RegisterRoutes
}
