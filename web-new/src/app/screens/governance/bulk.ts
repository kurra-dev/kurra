import type {
  BulkResult,
  BulkSelection,
  FilterBulkAction,
} from "@/components/filter-bulk";

import type {
  BatchEntry,
  OverrideInput,
  OverrideRef,
} from "../../lib/queries/governance";
import { governanceMessages as t } from "./governance.messages";
import { isAutomated, type GovernanceRow, type Lens } from "./governance-state";

export const RELEASE_ID = "release";
export const ESCALATE_ID = "escalate";

/** The bulk actions of a lens: Release everywhere; Escalate only for the isolated queue (a denylist entry is already final). */
export function bulkActions(
  lens: Lens,
  /** The server records a release reason: Release then confirms, with a Reason field. */
  reasonSupported = false,
): readonly FilterBulkAction[] {
  const release: FilterBulkAction = {
    id: RELEASE_ID,
    label: t.bulkRelease,
    doneLabel: t.bulkReleased,
    alreadyLabel: "",
    variant: "secondary",
    pinned: true,
    effect: t.bulkReleaseEffect,
    ...(reasonSupported ? { confirm: true } : {}),
  };
  if (lens === "block") return [release];
  return [
    release,
    {
      id: ESCALATE_ID,
      label: t.bulkEscalate,
      doneLabel: t.bulkEscalated,
      alreadyLabel: "",
      variant: "danger",
      pinned: true,
      effect: t.bulkEscalateEffect,
    },
  ];
}

export interface BulkWrites {
  set: (body: OverrideInput) => Promise<unknown>;
  clear: (ref: OverrideRef & { reason?: string }) => Promise<unknown>;
  /** All or nothing (the server's batch route); only called when the server advertises it. */
  batch: (entries: readonly BatchEntry[]) => Promise<unknown>;
  refresh: () => Promise<unknown>;
}

export interface BulkOptions {
  /** The server has the batch route: one atomic request instead of one call per row. */
  batch?: boolean;
  /** The reason typed in the Release confirmation (read when the action runs); empty or absent means none. */
  reason?: () => string;
}

const refOf = (r: GovernanceRow): OverrideRef => ({
  ecosystem: r.ecosystem,
  name: r.name,
  version: r.version,
});
const restoreOf = (r: GovernanceRow): OverrideInput => ({
  ...refOf(r),
  decision: r.decision,
  reason: r.reason,
});
const escalateOf = (r: GovernanceRow): OverrideInput => ({
  ...refOf(r),
  decision: "block",
  reason: r.reason,
});

const reasonOf = (e: unknown) =>
  e instanceof Error && e.message ? e.message : "Try again.";

/** Runs `step` for every row, a few at a time (a server without the batch route); resolves with the rows that failed. */
async function runAll(
  rows: readonly GovernanceRow[],
  step: (row: GovernanceRow) => Promise<unknown>,
): Promise<{ done: GovernanceRow[]; failed: GovernanceRow[]; error: unknown }> {
  const done: GovernanceRow[] = [];
  const failed: GovernanceRow[] = [];
  let error: unknown;
  const queue = [...rows];
  const worker = async () => {
    for (let row = queue.shift(); row; row = queue.shift()) {
      try {
        await step(row);
        done.push(row);
      } catch (e) {
        failed.push(row);
        error ??= e;
      }
    }
  };
  await Promise.all(Array.from({ length: Math.min(5, rows.length) }, worker));
  return { done, failed, error };
}

/**
 * The FilterBulk `perform` for the visible rows. Release skips automated entries and Escalate skips what is not
 * isolated (counted, never an error). Undo is the exact inverse: Release is set again with its decision and reason,
 * Escalate puts the artifact back into isolation. The original `set_by` is not restorable (the API stamps the caller).
 */
export function makePerform(
  rows: readonly GovernanceRow[],
  writes: BulkWrites,
  options: BulkOptions = {},
) {
  const byId = new Map(rows.map((r) => [r.id, r]));
  return async (
    action: FilterBulkAction,
    selection: BulkSelection,
  ): Promise<BulkResult> => {
    const ids =
      selection.mode === "ids" ? selection.ids : rows.map((r) => r.id);
    const picked = ids
      .map((id) => byId.get(id))
      .filter((r): r is GovernanceRow => r !== undefined);
    const release = action.id === RELEASE_ID;
    const eligible = picked.filter((r) =>
      release ? !isAutomated(r) : r.decision === "quarantine",
    );
    const skipped = ids.length - eligible.length;
    if (eligible.length === 0) return { status: "unchanged", skipped };

    const reason = options.reason?.().trim() || undefined;
    const inverse = (r: GovernanceRow): OverrideInput =>
      release ? restoreOf(r) : { ...restoreOf(r), decision: "quarantine" };

    if (options.batch) {
      // One transaction: every row changed or none did, so a failure keeps the whole selection for Retry.
      try {
        await writes.batch(
          eligible.map((r): BatchEntry =>
            release
              ? { action: "clear", ...refOf(r), reason }
              : { action: "set", ...escalateOf(r) },
          ),
        );
      } catch (e) {
        return {
          status: "failed",
          changed: 0,
          failedIds: eligible.map((r) => r.id),
          error: t.bulkBatchFailed(reasonOf(e)),
        };
      }
      await writes.refresh();
      const undo = async () => {
        try {
          await writes.batch(
            eligible.map((r): BatchEntry => ({ action: "set", ...inverse(r) })),
          );
        } finally {
          await writes.refresh();
        }
      };
      return { status: "applied", changed: eligible.length, skipped, undo };
    }

    const { done, failed, error } = await runAll(eligible, (r) =>
      release
        ? writes.clear({ ...refOf(r), reason })
        : writes.set(escalateOf(r)),
    );
    await writes.refresh();
    const undo = async () => {
      const back = await runAll(done, (r) => writes.set(inverse(r)));
      await writes.refresh();
      if (back.failed.length > 0) throw back.error;
    };
    if (failed.length > 0) {
      return {
        status: "failed",
        changed: done.length,
        failedIds: failed.map((r) => r.id),
        error: t.bulkFailed(reasonOf(error)),
        ...(done.length > 0 ? { undo } : {}),
      };
    }
    return { status: "applied", changed: done.length, skipped, undo };
  };
}

export { refOf, restoreOf, escalateOf, reasonOf };
