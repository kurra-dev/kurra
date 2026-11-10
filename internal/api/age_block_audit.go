package api

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registry"
)

const (
	// ageBlockAuditWindow is how long a repeat refusal of the same artifact
	// to the same caller stays unrecorded.
	ageBlockAuditWindow = 10 * time.Minute
	// ageBlockAuditMax bounds the repeats remembered per process.
	ageBlockAuditMax = 10000
)

// repeatWindow remembers keys for a window, so the first sighting is
// reported and repeats inside it are not. It is per process: with several
// replicas a caller can be recorded once on each.
type repeatWindow struct {
	mu     sync.Mutex
	window time.Duration
	max    int
	now    func() time.Time
	seen   map[string]time.Time
}

func newRepeatWindow(window time.Duration, max int) *repeatWindow {
	return &repeatWindow{window: window, max: max, now: time.Now, seen: make(map[string]time.Time)}
}

// first reports whether key has not been seen within the window and, if so,
// remembers it. A repeat inside the window does not extend it.
func (w *repeatWindow) first(key string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	now := w.now()
	if at, ok := w.seen[key]; ok && now.Sub(at) < w.window {
		return false
	}
	if len(w.seen) >= w.max {
		for k, at := range w.seen {
			if now.Sub(at) >= w.window {
				delete(w.seen, k)
			}
		}
		for k := range w.seen {
			if len(w.seen) < w.max-w.max/10 {
				break
			}
			delete(w.seen, k)
		}
	}
	w.seen[key] = now
	return true
}

var ageBlocks = newRepeatWindow(ageBlockAuditWindow, ageBlockAuditMax)

// auditAgeBlocked records a pull the minimum release age refused. It never
// fails the request: an audit write that errors is logged and dropped.
func auditAgeBlocked(c *gin.Context, deps Deps, principal auth.Principal, art registry.Artifact, v cache.AgeVerdict) {
	if deps.Audit == nil {
		return
	}
	if !ageBlocks.first(principal.TenantID + "\x00" + principal.Actor() + "\x00" + art.CacheKey()) {
		return
	}
	event := newAuditEvent(c, audit.ActionArtifactAgeBlocked)
	event.TenantID = principal.TenantID
	event.OrganizationID = principal.OrganizationID
	event.Artifact = art.CacheKey()
	event.Metadata["reason"] = v.Reason
	event.Metadata["floored"] = v.Floored
	event.Metadata["ecosystem"] = art.Ecosystem
	event.Metadata["name"] = art.Name
	event.Metadata["version"] = art.Version
	if !v.ReleasedAt.IsZero() {
		event.Metadata["released_at"] = v.ReleasedAt.UTC().Format(time.RFC3339)
	}
	if !v.AvailableAt.IsZero() {
		event.Metadata["available_at"] = v.AvailableAt.UTC().Format(time.RFC3339)
	}
	if v.Floored && !v.FirstSeenAt.IsZero() {
		event.Metadata["first_seen_at"] = v.FirstSeenAt.UTC().Format(time.RFC3339)
	}
	if err := deps.Audit.Record(c.Request.Context(), event); err != nil {
		slog.WarnContext(context.WithoutCancel(c.Request.Context()), "audit record failed", "err", err)
	}
}
