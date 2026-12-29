package osvingest

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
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
	reasonNotRequested     = "not_requested" // an extra family the edition no longer asks for
)

// firstSyncWarning is logged when a start queues ecosystems that have never
// been imported: the import is heavy, and on a small database every request
// slows until it ends.
const firstSyncWarning = "osvingest: first OSV advisory import started: about 1.3 GB is downloaded and several GB written to the database over an hour or more; on a small or burstable database requests are slow until it finishes. Each ecosystem logs \"osvingest: bootstrap complete\" with how many remain. To defer it, set advisories.osv.sync_enabled to false; to ease it, lower advisories.osv.workers"

// Recorder is the audit sink Reconcile writes to; *audit.Logger satisfies it.
type Recorder interface {
	Record(ctx context.Context, e audit.Event) error
}

// Reconcile makes the deployment's sync state match the configured switch:
// when enabled, every ecosystem osv.SyncEcosystems supports is enabled, plus
// extra, OSV families no kurra ecosystem maps to that are synced all the
// same (their records are stored, but never read as any ecosystem's);
// otherwise everything enabled is disabled. An enabled ecosystem that needs
// a full import, and whose retry backoff has elapsed, gets a bootstrap job.
// Every state change is audited as an operator action, once even when
// replicas reconcile at the same time; running it again with the same
// setting changes nothing.
func Reconcile(ctx context.Context, store osv.Store, enqueue jobqueue.Enqueuer, rec Recorder, enabled bool, extra []string) error {
	if !enabled {
		return reconcileTo(ctx, store, enqueue, rec, nil, reasonDisabledByConfig)
	}
	return reconcileWith(ctx, store, enqueue, rec, osv.SyncEcosystems(), extra, reasonUnsupported)
}

// reconcileTo enables exactly want and disables every other enabled
// ecosystem, recording disableReason for those, except reasonNotRequested
// for a family with no kurra ecosystem when the sync itself stays on.
func reconcileTo(ctx context.Context, store osv.Store, enqueue jobqueue.Enqueuer, rec Recorder, want []string, disableReason string) error {
	return reconcileWith(ctx, store, enqueue, rec, want, nil, disableReason)
}

// reconcileWith is reconcileTo for mapped plus extra, the families with no
// kurra ecosystem.
func reconcileWith(ctx context.Context, store osv.Store, enqueue jobqueue.Enqueuer, rec Recorder, mapped, extra []string, disableReason string) error {
	for _, eco := range extra {
		if kurraEcosystemFor(eco) != "" {
			return fmt.Errorf("osvingest: reconcile: extra ecosystem %q is already synced as a kurra ecosystem", eco)
		}
		if strings.Contains(eco, ":") || !osv.FromOSVDev(eco) {
			return fmt.Errorf("osvingest: reconcile: extra ecosystem %q is not an OSV family on osv.dev", eco)
		}
	}
	want := append(slices.Clone(mapped), extra...)
	firstSync := 0
	defer func() {
		if firstSync > 0 {
			slog.WarnContext(ctx, firstSyncWarning, "ecosystems", firstSync)
		}
	}()
	for _, eco := range want {
		kurraEco := kurraEcosystemFor(eco)
		if kurraEco == "" && !slices.Contains(extra, eco) {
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
			if state.LastFullSyncAt.IsZero() {
				firstSync++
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
			reason := disableReason
			if reason == reasonUnsupported && kurraEcosystemFor(eco) == "" {
				reason = reasonNotRequested
			}
			record(ctx, rec, audit.ActionOSVSyncDisable, eco, reason)
		}
	}
	return nil
}

func record(ctx context.Context, rec Recorder, action, ecosystem, reason string) {
	event := audit.Event{
		Actor:  audit.ActorOperatorConfig,
		Action: action,
		Metadata: map[string]any{
			"ecosystem": ecosystem,
			"reason":    reason,
		},
	}
	if err := rec.Record(ctx, event); err != nil {
		slog.WarnContext(ctx, "audit record failed", "err", err)
	}
}
