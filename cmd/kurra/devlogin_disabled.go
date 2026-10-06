//go:build !devlogin

package main

import (
	"context"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"
	"go.opentelemetry.io/otel/trace"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/session"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// newDevLoginExtension is nil in every normal build — see
// devlogin_enabled.go and internal/devlogin's package doc. Deliberately
// does not import internal/devlogin: that keeps the static dev
// credential physically out of this binary, not just unreachable
// within it.
func newDevLoginExtension(ctx context.Context, database *bun.DB, sessions session.Store, tenancyStore tenancy.Store, auditLogger *audit.Logger, tp trace.TracerProvider, maxLifetime, idleTimeout time.Duration) func(gin.IRoutes) {
	return nil
}
