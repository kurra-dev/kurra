import { describe, expect, it, vi } from "vitest";

import type { FilterBulkAction } from "@/components/filter-bulk";

import { makePerform, type BulkWrites } from "./override-bulk";
import { toRow } from "./override-state";
import type { OverrideMessages } from "./overrides.messages";

const messages = {
  bulkBatchFailed: (r: string) => `none: ${r}`,
  bulkFailed: (r: string) => `some: ${r}`,
} as unknown as OverrideMessages;

const action = { id: "clear" } as FilterBulkAction;

const rows = [
  toRow({
    ecosystem: "npm",
    name: "a",
    decision: "block",
    reason: "bad",
    scope: "all",
    accepted_advisory_ids: [],
    set_by: "ada",
    set_at: "2026-09-29T10:00:00Z",
  }),
  toRow({
    ecosystem: "npm",
    name: "b",
    version: "1.0.0",
    decision: "block",
    scope: "all",
    accepted_advisory_ids: [],
    set_by: "ada",
    set_at: "2026-09-29T10:00:00Z",
  }),
  toRow({
    ecosystem: "npm",
    name: "nobody",
    decision: "block",
    scope: "all",
    accepted_advisory_ids: [],
    set_at: "2026-09-29T10:00:00Z",
  }),
];

const writes = (over: Partial<BulkWrites> = {}): BulkWrites => ({
  set: vi.fn(async () => undefined),
  clear: vi.fn(async () => undefined),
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
  it("clears each row, skips a block nobody set and undoes by setting the blocks again", async () => {
    const w = writes();
    const perform = makePerform(rows, w, options);
    const result = await perform(action, { mode: "all" } as never);
    expect(result).toMatchObject({
      status: "applied",
      changed: 2,
      skipped: 1,
    });
    expect(w.clear).toHaveBeenCalledTimes(2);
    expect(w.clear).toHaveBeenCalledWith(
      expect.objectContaining({ name: "a", reason: "no longer needed" }),
    );
    if (result.status === "applied") await result.undo?.();
    expect(w.set).toHaveBeenCalledWith(
      expect.objectContaining({ name: "a", decision: "block", reason: "bad" }),
    );
  });

  it("sends one batch request when the server has the route", async () => {
    const w = writes();
    const perform = makePerform(rows, w, { ...options, batch: true });
    await perform(action, { mode: "all" } as never);
    expect(w.batch).toHaveBeenCalledTimes(1);
    expect(w.clear).not.toHaveBeenCalled();
    expect(vi.mocked(w.batch).mock.calls[0]?.[0]).toHaveLength(2);
  });

  it("keeps the whole selection when the batch is rejected", async () => {
    const w = writes({
      batch: vi.fn(async () => {
        throw new Error("nope");
      }),
    });
    const perform = makePerform(rows, w, { ...options, batch: true });
    const result = await perform(action, { mode: "all" } as never);
    expect(result).toMatchObject({
      status: "failed",
      changed: 0,
      error: "none: Error: nope",
    });
  });

  it("reports rows that failed without a batch", async () => {
    const w = writes({
      clear: vi.fn(async (ref) => {
        if (ref.name === "b") throw new Error("boom");
      }),
    });
    const perform = makePerform(rows, w, options);
    const result = await perform(action, { mode: "all" } as never);
    expect(result).toMatchObject({ status: "failed", changed: 1 });
    expect(result.status === "failed" && result.failedIds).toHaveLength(1);
  });

  it("changes nothing when only blocks nobody set are selected", async () => {
    const w = writes();
    const perform = makePerform(rows, w, options);
    const result = await perform(action, {
      mode: "ids",
      ids: [rows[2]!.id],
    } as never);
    expect(result).toEqual({ status: "unchanged", skipped: 1 });
    expect(w.clear).not.toHaveBeenCalled();
  });
});
