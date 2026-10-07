import { describe, expect, it } from "vitest";

import { JOB_STATES } from "../../lib/types-jobs";
import {
  activeJobs,
  canCancel,
  canRetry,
  cancelBlock,
  jobStateTone,
  retryBlock,
} from "./job-actions";

describe("retry", () => {
  it("is allowed in every state except running and available", () => {
    const allowed = JOB_STATES.filter((state) => canRetry({ state }));
    expect(allowed).toEqual([
      "pending",
      "scheduled",
      "retryable",
      "completed",
      "cancelled",
      "discarded",
    ]);
    expect(retryBlock({ state: "running" })).toBe("in-flight");
    expect(retryBlock({ state: "available" })).toBe("in-flight");
    expect(retryBlock({ state: "discarded" })).toBeNull();
  });
});

describe("cancel", () => {
  it("is allowed until the job has a finalized time", () => {
    expect(canCancel({})).toBe(true);
    expect(canCancel({ finalized_at: undefined })).toBe(true);
    expect(canCancel({ finalized_at: "2026-10-07T01:00:00Z" })).toBe(false);
    expect(cancelBlock({ finalized_at: "2026-10-07T01:00:00Z" })).toBe(
      "finished",
    );
  });
});

describe("state tone", () => {
  it("maps each state to its tone and an unknown state to neutral", () => {
    expect(jobStateTone("running")).toBe("info");
    expect(jobStateTone("available")).toBe("info");
    expect(jobStateTone("pending")).toBe("neutral");
    expect(jobStateTone("scheduled")).toBe("neutral");
    expect(jobStateTone("retryable")).toBe("warning");
    expect(jobStateTone("completed")).toBe("success");
    expect(jobStateTone("cancelled")).toBe("muted");
    expect(jobStateTone("discarded")).toBe("danger");
    expect(jobStateTone("something-new")).toBe("neutral");
  });
});

describe("queue headline", () => {
  it("adds running and available", () => {
    expect(
      activeJobs({
        counts: {
          pending: 9,
          scheduled: 9,
          available: 3,
          running: 2,
          retryable: 9,
          completed: 9,
          cancelled: 9,
          discarded: 9,
        },
      }),
    ).toBe(5);
  });
});
