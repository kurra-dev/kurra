// Response shapes of the organization background-job endpoints (internal/api/jobs.go).

/** Job states in lifecycle order. */
export const JOB_STATES = [
  "pending",
  "scheduled",
  "available",
  "running",
  "retryable",
  "completed",
  "cancelled",
  "discarded",
] as const;
export type JobState = (typeof JOB_STATES)[number];

/** A deployment shows every job; with more than one organization only the organization's tenants' jobs. */
export type JobScope = "deployment" | "organization";

export interface JobQueueCounts {
  pending: number;
  scheduled: number;
  available: number;
  running: number;
  retryable: number;
  completed: number;
  cancelled: number;
  discarded: number;
}

export interface JobQueue {
  name: string;
  /** Set while the queue is paused. */
  paused_at?: string;
  counts: JobQueueCounts;
}

export interface JobKind {
  kind: string;
  queue: string;
}

export interface JobError {
  attempt: number;
  at: string;
  error: string;
  trace?: string;
}

export interface Job {
  id: string;
  kind: string;
  queue: string;
  state: JobState | (string & {});
  attempt: number;
  max_attempts: number;
  priority: number;
  tenant_id?: string;
  tags?: string[];
  created_at: string;
  scheduled_at: string;
  attempted_at?: string;
  finalized_at?: string;
  /** Detail only. */
  args?: Record<string, unknown>;
  attempted_by?: string[];
  errors?: JobError[];
}

export interface PeriodicJob {
  kind: string;
  queue: string;
  interval_seconds: number;
  last_job?: Job;
  next_run_at?: string;
}

export interface JobsPage {
  data: Job[];
  meta: {
    scope: JobScope;
    limit: number;
    has_more: boolean;
    next_cursor?: string;
  };
}

export interface JobScoped<T> {
  data: T;
  meta: { scope: JobScope };
}

/** The list filters, as lists of values. */
export interface JobFilters {
  queue: string[];
  state: string[];
  kind: string[];
}
