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
import { isAutomated, type OverrideRow } from "./override-state";
import type { OverrideMessages } from "./overrides.messages";

export const CLEAR_ID = "clear";

/** The one bulk action of the manual blocks list. */
export function bulkActions(t: OverrideMessages): readonly FilterBulkAction[] {
  return [
    {
      id: CLEAR_ID,
      label: t.bulkClear,
      doneLabel: t.bulkCleared,
      alreadyLabel: "",
      variant: "secondary",
      pinned: true,
      effect: t.bulkClearEffect,
      // The server records a reason when a block is cleared: Clear confirms, with a Reason field.
      confirm: true,
    },
  ];
}

export interface BulkWrites {
  /** All or nothing (the server's batch route). */
  batch: (entries: readonly BatchEntry[]) => Promise<unknown>;
  refresh: () => Promise<unknown>;
}

export interface BulkOptions {
  /** The reason typed in the Clear confirmation (read when the action runs); empty or absent means none. */
  reason?: () => string;
  /** The page's copy, and the way an API failure becomes a sentence. */
  messages: OverrideMessages;
  describeError: (error: unknown) => string;
}

export const refOf = (r: OverrideRow): OverrideRef => ({
  ecosystem: r.ecosystem,
  ...(r.hosted ? { hosted: true } : {}),
  name: r.name,
  version: r.version,
});
/** The write that puts a cleared block back. */
export const restoreOf = (r: OverrideRow): OverrideInput => ({
  ...refOf(r),
  decision: "block",
  reason: r.reason,
});

/**
 * The FilterBulk `perform` for the visible rows. Clear skips rows with no person recorded (counted, never an error).
 * Undo is the exact inverse: the block is set again with its reason. The original `set_by_id` is not restorable (the API
 * stamps the caller).
 */
export function makePerform(
  rows: readonly OverrideRow[],
  writes: BulkWrites,
  options: BulkOptions,
) {
  const t = options.messages;
  const byId = new Map(rows.map((r) => [r.id, r]));
  return async (
    _action: FilterBulkAction,
    selection: BulkSelection,
  ): Promise<BulkResult> => {
    const ids =
      selection.mode === "ids" ? selection.ids : rows.map((r) => r.id);
    const picked = ids
      .map((id) => byId.get(id))
      .filter((r): r is OverrideRow => r !== undefined);
    const eligible = picked.filter((r) => !isAutomated(r));
    const skipped = ids.length - eligible.length;
    if (eligible.length === 0) return { status: "unchanged", skipped };

    const reason = options.reason?.().trim() || undefined;

    // One transaction: every row changed or none did, so a failure keeps the whole selection for Retry.
    try {
      await writes.batch(
        eligible.map((r): BatchEntry => ({
          action: "clear",
          ...refOf(r),
          reason,
        })),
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
          eligible.map((r): BatchEntry => ({
            action: "set",
            ...restoreOf(r),
          })),
        );
      } finally {
        await writes.refresh();
      }
    };
    return { status: "applied", changed: eligible.length, skipped, undo };
  };
}
