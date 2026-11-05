import { describe, expect, it, vi } from "vitest";

import type { FilterBulkAction } from "@/components/filter-bulk";

import { makePerform, type BulkWrites } from "./override-bulk";
import { toRow } from "./override-state";
import type { OverrideMessages } from "./overrides.messages";

const messages = {
  bulkBatchFailed: (r: string) => `none: ${r}`,
} as unknown as OverrideMessages;

const action = { id: "clear" } as FilterBulkAction;

const rows = [
  toRow({
    ecosystem: "npm",
    hosted: false,
    name: "a",
    decision: "block",
    reason: "bad",
    scope: "all",
    accepted_advisory_ids: [],
    set_by_id: "ada",
    set_at: "2026-09-29T10:00:00Z",
  }),
  toRow({
    ecosystem: "npm",
    hosted: false,
    name: "b",
    version: "1.0.0",
    decision: "block",
    scope: "all",
    accepted_advisory_ids: [],
    set_by_id: "ada",
    set_at: "2026-09-29T10:00:00Z",
  }),
  toRow({
    ecosystem: "npm",
    hosted: false,
    name: "nobody",
    decision: "block",
    scope: "all",
    accepted_advisory_ids: [],
    set_at: "2026-09-29T10:00:00Z",
  }),
];

const writes = (over: Partial<BulkWrites> = {}): BulkWrites => ({
  batch: vi.fn(async () => undefined),
  refresh: vi.fn(async () => undefined),
  ...over,
});

const options = {
  messages,
  describeError: (e: unknown) => String(e),
  reason: () => " no longer needed ",
};

describe("makePerform", () => {
  it("clears the rows in one batch, skips a block nobody set and undoes by setting the blocks again", async () => {
    const w = writes();
    const perform = makePerform(rows, w, options);
    const result = await perform(action, { mode: "all" } as never);
    expect(result).toMatchObject({
      status: "applied",
      changed: 2,
      skipped: 1,
    });
    expect(w.batch).toHaveBeenCalledTimes(1);
    const cleared = vi.mocked(w.batch).mock.calls[0]?.[0];
    expect(cleared).toHaveLength(2);
    expect(cleared?.[0]).toMatchObject({
      action: "clear",
      name: "a",
      reason: "no longer needed",
    });
    if (result.status === "applied") await result.undo?.();
    expect(w.batch).toHaveBeenCalledTimes(2);
    expect(vi.mocked(w.batch).mock.calls[1]?.[0][0]).toMatchObject({
      action: "set",
      name: "a",
      decision: "block",
      reason: "bad",
    });
  });

  it("clears and restores a hosted package's block with hosted, and a mirror's without it", async () => {
    const hosted = toRow({ ...rows[0]!, hosted: true });
    const w = writes();
    const perform = makePerform([rows[0]!, hosted], w, options);
    const result = await perform(action, { mode: "all" } as never);
    expect(result).toMatchObject({ status: "applied", changed: 2 });
    const [mirrorClear, hostedClear] = vi.mocked(w.batch).mock.calls[0]![0];
    expect(mirrorClear).not.toHaveProperty("hosted");
    expect(hostedClear).toMatchObject({
      action: "clear",
      ecosystem: "npm",
      hosted: true,
      name: "a",
    });
    if (result.status === "applied") await result.undo?.();
    expect(vi.mocked(w.batch).mock.calls[1]?.[0][1]).toMatchObject({
      action: "set",
      ecosystem: "npm",
      hosted: true,
      name: "a",
      decision: "block",
    });
  });

  it("keeps the whole selection when the batch is rejected", async () => {
    const w = writes({
      batch: vi.fn(async () => {
        throw new Error("nope");
      }),
    });
    const perform = makePerform(rows, w, options);
    const result = await perform(action, { mode: "all" } as never);
    expect(result).toMatchObject({
      status: "failed",
      changed: 0,
      error: "none: Error: nope",
    });
  });

  it("changes nothing when only blocks nobody set are selected", async () => {
    const w = writes();
    const perform = makePerform(rows, w, options);
    const result = await perform(action, {
      mode: "ids",
      ids: [rows[2]!.id],
    } as never);
    expect(result).toEqual({ status: "unchanged", skipped: 1 });
    expect(w.batch).not.toHaveBeenCalled();
  });
});
