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
import type { GovernanceMessages } from "./governance.messages";
import { isAutomated, type GovernanceRow, type Lens } from "./governance-state";

export const RELEASE_ID = "release";
export const ESCALATE_ID = "escalate";

/** The bulk actions of a lens: Clear everywhere; Block only for the quarantined list (a blocked package is already blocked). */
export function bulkActions(
  t: GovernanceMessages,
  lens: Lens,
  /** The server records a reason when a decision is cleared: Clear then confirms, with a Reason field. */
  reasonSupported = false,
): readonly FilterBulkAction[] {
  const release: FilterBulkAction = {
    id: RELEASE_ID,
    label: t.bulkClear,
    doneLabel: t.bulkCleared,
    alreadyLabel: "",
    variant: "secondary",
    pinned: true,
    effect: t.bulkClearEffect,
    ...(reasonSupported ? { confirm: true } : {}),
  };
  if (lens === "block") return [release];
  return [
    release,
    {
      id: ESCALATE_ID,
      label: t.bulkBlock,
      doneLabel: t.bulkBlocked,
      alreadyLabel: "",
      variant: "danger",
      pinned: true,
      effect: t.bulkBlockEffect,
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
  /** The reason typed in the Clear confirmation (read when the action runs); empty or absent means none. */
  reason?: () => string;
  /** The page's copy, and the way an API failure becomes a sentence. */
  messages: GovernanceMessages;
  describeError: (error: unknown) => string;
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
 * The FilterBulk `perform` for the visible rows. Clear skips rows with no person recorded and Block skips what is
 * not quarantined (counted, never an error). Undo is the exact inverse: Clear sets the decision again with its
 * reason, Block puts the package back into quarantine. The original `set_by` is not restorable (the API stamps the
 * caller).
 */
export function makePerform(
  rows: readonly GovernanceRow[],
  writes: BulkWrites,
  options: BulkOptions,
) {
  const t = options.messages;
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
          error: t.bulkBatchFailed(options.describeError(e)),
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
        error: t.bulkFailed(options.describeError(error)),
        ...(done.length > 0 ? { undo } : {}),
      };
    }
    return { status: "applied", changed: done.length, skipped, undo };
  };
}

export { refOf, restoreOf, escalateOf };
