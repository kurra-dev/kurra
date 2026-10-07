import type { Job, JobQueue } from "../../lib/types-jobs";

export type JobStateTone =
  "info" | "neutral" | "muted" | "warning" | "success" | "danger";

/** The tone of a state; a state this app does not know reads neutral. */
export function jobStateTone(state: string): JobStateTone {
  switch (state) {
    case "running":
    case "available":
      return "info";
    case "retryable":
      return "warning";
    case "completed":
      return "success";
    case "cancelled":
      return "muted";
    case "discarded":
      return "danger";
    default:
      return "neutral";
  }
}

/** The active work of a queue: jobs running now plus jobs ready to run. */
export const activeJobs = (q: Pick<JobQueue, "counts">) =>
  q.counts.running + q.counts.available;

/** Why an action is unavailable on a job, or null when it is allowed. */
export type RetryBlock = "in-flight" | null;
export type CancelBlock = "finished" | null;

/** A job that is running or about to run cannot be retried. */
export function retryBlock(job: Pick<Job, "state">): RetryBlock {
  return job.state === "running" || job.state === "available"
    ? "in-flight"
    : null;
}

/** A finished job (it has a finalized time) cannot be cancelled. */
export function cancelBlock(job: Pick<Job, "finalized_at">): CancelBlock {
  return job.finalized_at ? "finished" : null;
}

export const canRetry = (job: Pick<Job, "state">) => retryBlock(job) === null;
export const canCancel = (job: Pick<Job, "finalized_at">) =>
  cancelBlock(job) === null;
