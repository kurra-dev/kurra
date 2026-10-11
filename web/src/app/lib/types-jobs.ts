// Shapes of the organization background-job endpoints (internal/api/jobs.go), from the generated schema.
import { allOf, type Schema } from "./api-types";

type JobResponse = Schema<"internal_api.jobResponse">;

export type JobState = JobResponse["state"];
/** Job states in lifecycle order. */
export const JOB_STATES = allOf<JobState>()([
  "pending",
  "scheduled",
  "available",
  "running",
  "retryable",
  "completed",
  "cancelled",
  "discarded",
]);

/** Self-hosted shows every job; SaaS shows an organization only its tenants' jobs. */
export type JobScope = Schema<"internal_api.jobScopeMeta">["scope"];

// The spec types the counts as a string-keyed map; the server fills every state for every queue.
export type JobQueueCounts = { readonly [S in JobState]: number };

/** `paused_at` is set while the queue is paused. */
export type JobQueue = Omit<
  Schema<"internal_api.jobQueueResponse">,
  "counts"
> & {
  counts: JobQueueCounts;
};

export type JobKind = Schema<"internal_api.jobKindResponse">;

export type JobError = Schema<"internal_api.jobAttemptErrorResponse">;

/** `args`, `attempted_by` and `errors` are on the detail only. */
export type Job = JobResponse;

export type PeriodicJob = Schema<"internal_api.periodicJobResponse">;

export type JobsPage = Schema<"internal_api.jobListResponse">;

// The queue, kind and periodic-job lists share this envelope; the spec has one schema per list.
export interface JobScoped<T> {
  data: T;
  meta: Schema<"internal_api.jobScopeMeta">;
}

/** The list filters, as lists of values. */
export interface JobFilters {
  queue: string[];
  state: string[];
  kind: string[];
}
