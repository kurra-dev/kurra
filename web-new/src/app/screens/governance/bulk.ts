import type {
  BulkResult,
  BulkSelection,
  FilterBulkAction,
} from "@/components/filter-bulk";

import type { OverrideInput, OverrideRef } from "../../lib/queries/governance";
import { governanceMessages as t } from "./governance.messages";
import { isAutomated, type GovernanceRow, type Lens } from "./governance-state";

export const RELEASE_ID = "release";
export const ESCALATE_ID = "escalate";

/** The bulk actions of a lens: Release everywhere; Escalate only for the isolated queue (a denylist entry is already final). */
export function bulkActions(lens: Lens): readonly FilterBulkAction[] {
  const release: FilterBulkAction = {
    id: RELEASE_ID,
    label: t.bulkRelease,
    doneLabel: t.bulkReleased,
    alreadyLabel: "",
    variant: "secondary",
    pinned: true,
    effect: t.bulkReleaseEffect,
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
  clear: (ref: OverrideRef) => Promise<unknown>;
  refresh: () => Promise<unknown>;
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

/** Runs `step` for every row, a few at a time (the API has no batch route); resolves with the ids that failed. */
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

    const { done, failed, error } = await runAll(eligible, (r) =>
      release ? writes.clear(refOf(r)) : writes.set(escalateOf(r)),
    );
    await writes.refresh();
    const undo = async () => {
      const back = await runAll(done, (r) =>
        release
          ? writes.set(restoreOf(r))
          : writes.set({ ...restoreOf(r), decision: "quarantine" }),
      );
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
