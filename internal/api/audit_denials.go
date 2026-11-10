package api

import (
	"log/slog"
	"maps"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
)

const auditLoggerContextKey = "kurra.audit_logger"

// WithAuditLogger puts the audit logger on the request context for the
// middleware that has no Deps of its own (registry resolution and the registry
// hosts), so a refusal they make can be recorded. A nil logger records nothing.
// It also puts the request origin on the request's context, so every event
// recorded while serving it carries the client IP and user agent.
func WithAuditLogger(l *audit.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		if l != nil {
			c.Set(auditLoggerContextKey, l)
		}
		c.Request = c.Request.WithContext(audit.WithRequestOrigin(c.Request.Context(), c.ClientIP(), c.Request.UserAgent()))
		c.Next()
	}
}

// auditLoggerFrom is the logger WithAuditLogger put on the request, or nil.
func auditLoggerFrom(c *gin.Context) *audit.Logger {
	v, ok := c.Get(auditLoggerContextKey)
	if !ok {
		return nil
	}
	logger, _ := v.(*audit.Logger)
	return logger
}

// recordDenial records a refused token action as an audit event. It never fails
// the request: an audit write error is logged and dropped, as everywhere else.
func recordDenial(c *gin.Context, action string, meta map[string]any) {
	logger := auditLoggerFrom(c)
	if logger == nil {
		return
	}
	event := newAuditEvent(c, action)
	maps.Copy(event.Metadata, meta)
	if tokenID := PrincipalFrom(c).TokenID; tokenID != "" {
		event.Metadata["token_id"] = tokenID
	}
	if err := logger.Record(c.Request.Context(), event); err != nil {
		slog.WarnContext(c.Request.Context(), "audit record failed", "action", action, "err", err)
	}
}

// denialWindow is how long a repeat of the same refusal is not recorded again.
const denialWindow = time.Minute

// denialSampler lets one refusal per key through each window, so a client that
// keeps retrying a registry its token can't use writes one audit row a minute
// instead of one per request.
type denialSampler struct {
	mu   sync.Mutex
	seen map[string]time.Time
}

// maxSampled bounds the sampler's memory: past it, expired entries are dropped.
const maxSampled = 10_000

var registryDenials = &denialSampler{seen: make(map[string]time.Time)}

func (s *denialSampler) allow(key string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if last, ok := s.seen[key]; ok && now.Sub(last) < denialWindow {
		return false
	}
	if len(s.seen) >= maxSampled {
		for k, t := range s.seen {
			if now.Sub(t) >= denialWindow {
				delete(s.seen, k)
			}
		}
	}
	s.seen[key] = now
	return true
}

// recordRegistryDenied records that a token was turned away from a registry it
// is not scoped to, at most once a minute per token and registry.
func recordRegistryDenied(c *gin.Context, registryID string) {
	// Without a logger there is nothing to sample, and the key must stay free.
	if auditLoggerFrom(c) == nil {
		return
	}
	tokenID := PrincipalFrom(c).TokenID
	if !registryDenials.allow(tokenID+"|"+registryID, time.Now()) {
		return
	}
	recordDenial(c, audit.ActionTokenRegistryDenied, map[string]any{
		"registry_id": registryID, "method": c.Request.Method, "path": c.Request.URL.Path,
	})
}

// recordTokenCreateRefused records that a token could not be created because
// it would exceed what its creator holds (or because the creator may not create
// tokens at all). reason is a stable, short code; meta, which may be nil, adds
// to it.
func recordTokenCreateRefused(c *gin.Context, reason string, meta map[string]any) {
	m := map[string]any{"reason": reason}
	maps.Copy(m, meta)
	recordDenial(c, audit.ActionTokenCreateRefused, m)
}
