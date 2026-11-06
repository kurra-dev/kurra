package osvingest

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/jobqueue"
	"github.com/kurra-dev/kurra/internal/osv"
)

// Reasons recorded in an audit event's metadata.
const (
	reasonEnabled          = "enabled"
	reasonDisabledByConfig = "disabled_by_config"
	reasonUnsupported      = "unsupported"
)

// Recorder is the audit sink Reconcile writes to; *audit.Logger satisfies it.
type Recorder interface {
	Record(ctx context.Context, e audit.Event) error
}

// Reconcile makes the deployment's sync state match the configured switch:
// when enabled, every ecosystem osv.SyncEcosystems supports is enabled;
// otherwise everything enabled is disabled. An enabled ecosystem that needs
// a full import, and whose retry backoff has elapsed, gets a bootstrap job.
// Every state change is audited as an operator action, once even when
// replicas reconcile at the same time; running it again with the same
// setting changes nothing.
func Reconcile(ctx context.Context, store osv.Store, enqueue jobqueue.Enqueuer, rec Recorder, enabled bool) error {
	if !enabled {
		return reconcileTo(ctx, store, enqueue, rec, nil, reasonDisabledByConfig)
	}
	return reconcileTo(ctx, store, enqueue, rec, osv.SyncEcosystems(), reasonUnsupported)
}

// reconcileTo enables exactly want and disables every other enabled
// ecosystem, recording disableReason for those.
func reconcileTo(ctx context.Context, store osv.Store, enqueue jobqueue.Enqueuer, rec Recorder, want []string, disableReason string) error {
	for _, eco := range want {
		kurraEco := kurraEcosystemFor(eco)
		if kurraEco == "" {
			return fmt.Errorf("osvingest: reconcile: unsupported ecosystem %q", eco)
		}
		changed, err := store.EnableEcosystem(ctx, eco, kurraEco)
		if err != nil {
			return fmt.Errorf("osvingest: reconcile: enable %s: %w", eco, err)
		}
		if changed {
			record(ctx, rec, audit.ActionOSVSyncEnable, eco, reasonEnabled)
		}
		state, _, err := store.GetSyncState(ctx, eco)
		if err != nil {
			return fmt.Errorf("osvingest: reconcile: load sync state for %s: %w", eco, err)
		}
		if osv.FromOSVDev(eco) && needsBootstrap(state) && bootstrapDue(state, time.Now()) {
			if _, err := enqueue.Insert(ctx, BootstrapArgs{Ecosystem: eco}, nil); err != nil {
				return fmt.Errorf("osvingest: reconcile: enqueue bootstrap for %s: %w", eco, err)
			}
		}
	}

	current, err := store.ListEnabledEcosystems(ctx)
	if err != nil {
		return fmt.Errorf("osvingest: reconcile: list enabled ecosystems: %w", err)
	}
	slices.Sort(current)
	for _, eco := range current {
		if slices.Contains(want, eco) {
			continue
		}
		changed, err := store.DisableEcosystem(ctx, eco)
		if err != nil {
			return fmt.Errorf("osvingest: reconcile: disable %s: %w", eco, err)
		}
		if changed {
			record(ctx, rec, audit.ActionOSVSyncDisable, eco, disableReason)
		}
	}
	return nil
}

func record(ctx context.Context, rec Recorder, action, ecosystem, reason string) {
	verb := "enabled"
	if action == audit.ActionOSVSyncDisable {
		verb = "disabled"
	}
	event := audit.Event{
		Actor:  audit.ActorOperatorConfig,
		Action: action,
		Detail: fmt.Sprintf("proactive OSV sync %s for %s (%s)", verb, ecosystem, reason),
		Metadata: map[string]any{
			"ecosystem": ecosystem,
			"reason":    reason,
		},
	}
	if err := rec.Record(ctx, event); err != nil {
		slog.WarnContext(ctx, "audit record failed", "err", err)
	}
}
