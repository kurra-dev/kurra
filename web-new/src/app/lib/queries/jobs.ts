// Organization > Background jobs queries (internal/api/jobs.go). Every key sits under ["org-jobs", orgID], so a write
// refreshes the queues, the list, the periodic jobs and an open job at once.
import {
  keepPreviousData,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";

import { request } from "../api";
import type {
  Job,
  JobFilters,
  JobKind,
  JobQueue,
  JobScoped,
  JobsPage,
  PeriodicJob,
} from "../types-jobs";
import { ACTIVITY_RETRY_DELAY_MS, retryActivity } from "./activity";

const MINUTE = 60 * 1000;

const base = (orgID: string) => `/api/v1/organizations/${orgID}`;

function queryString(params: Record<string, string | number | undefined>) {
  const q = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) {
    if (value !== undefined && value !== "") q.set(key, String(value));
  }
  const qs = q.toString();
  return qs ? `?${qs}` : "";
}

export const jobsApi = {
  queues: (orgID: string) =>
    request<JobScoped<JobQueue[]>>("GET", `${base(orgID)}/job-queues`),
  pause: (orgID: string, queue: string) =>
    request<void>(
      "POST",
      `${base(orgID)}/job-queues/${encodeURIComponent(queue)}/pause`,
    ),
  resume: (orgID: string, queue: string) =>
    request<void>(
      "POST",
      `${base(orgID)}/job-queues/${encodeURIComponent(queue)}/resume`,
    ),
  kinds: (orgID: string) =>
    request<JobScoped<JobKind[]>>("GET", `${base(orgID)}/job-kinds`),
  list: (
    orgID: string,
    filters: JobFilters,
    page: { cursor?: string; limit?: number },
  ) =>
    request<JobsPage>(
      "GET",
      `${base(orgID)}/jobs${queryString({
        queue: filters.queue.join(","),
        state: filters.state.join(","),
        kind: filters.kind.join(","),
        cursor: page.cursor,
        limit: page.limit,
      })}`,
    ),
  get: (orgID: string, id: string) =>
    request<Job>("GET", `${base(orgID)}/jobs/${encodeURIComponent(id)}`),
  retry: (orgID: string, id: string) =>
    request<Job>("POST", `${base(orgID)}/jobs/${encodeURIComponent(id)}/retry`),
  cancel: (orgID: string, id: string) =>
    request<Job>(
      "POST",
      `${base(orgID)}/jobs/${encodeURIComponent(id)}/cancel`,
    ),
  periodic: (orgID: string) =>
    request<JobScoped<PeriodicJob[]>>("GET", `${base(orgID)}/periodic-jobs`),
  runPeriodic: (orgID: string, kind: string) =>
    request<Job>(
      "POST",
      `${base(orgID)}/periodic-jobs/${encodeURIComponent(kind)}/runs`,
    ),
};

export const jobKeys = {
  prefix: (orgID: string) => ["org-jobs", orgID] as const,
  queues: (orgID: string) => ["org-jobs", orgID, "queues"] as const,
  kinds: (orgID: string) => ["org-jobs", orgID, "kinds"] as const,
  periodic: (orgID: string) => ["org-jobs", orgID, "periodic"] as const,
  list: (
    orgID: string,
    filters: JobFilters,
    cursor: string | undefined,
    limit: number,
  ) => ["org-jobs", orgID, "list", filters, cursor ?? null, limit] as const,
  job: (orgID: string, id: string) => ["org-jobs", orgID, "job", id] as const,
};

const retryOptions = {
  retry: retryActivity,
  retryDelay: ACTIVITY_RETRY_DELAY_MS,
};

/** Queue counts; they move, so they are stale after half a minute and refetch on focus. */
export function useJobQueues(orgID: string, enabled = true) {
  return useQuery({
    queryKey: jobKeys.queues(orgID),
    queryFn: () => jobsApi.queues(orgID),
    staleTime: 30 * 1000,
    enabled,
    ...retryOptions,
  });
}

export function useJobKinds(orgID: string, enabled = true) {
  return useQuery({
    queryKey: jobKeys.kinds(orgID),
    queryFn: () => jobsApi.kinds(orgID),
    staleTime: 5 * MINUTE,
    enabled,
    ...retryOptions,
  });
}

export function usePeriodicJobs(orgID: string, enabled = true) {
  return useQuery({
    queryKey: jobKeys.periodic(orgID),
    queryFn: () => jobsApi.periodic(orgID),
    staleTime: 30 * 1000,
    enabled,
    ...retryOptions,
  });
}

/** One page of jobs, newest first. The cursor only moves forward; the last page shows while the next loads. */
export function useJobs(
  orgID: string,
  filters: JobFilters,
  cursor: string | undefined,
  limit: number,
  enabled = true,
) {
  return useQuery({
    queryKey: jobKeys.list(orgID, filters, cursor, limit),
    queryFn: () => jobsApi.list(orgID, filters, { cursor, limit }),
    placeholderData: keepPreviousData,
    enabled,
    ...retryOptions,
  });
}

export function useJob(orgID: string, id: string | undefined, enabled = true) {
  return useQuery({
    queryKey: jobKeys.job(orgID, id ?? ""),
    queryFn: () => jobsApi.get(orgID, id ?? ""),
    enabled: enabled && id !== undefined,
    ...retryOptions,
  });
}

/** Every write refreshes everything under the organization's jobs. */
function useRefresh(orgID: string) {
  const client = useQueryClient();
  return () => client.invalidateQueries({ queryKey: jobKeys.prefix(orgID) });
}

export function useRetryJob(orgID: string) {
  const refresh = useRefresh(orgID);
  return useMutation({
    mutationFn: (id: string) => jobsApi.retry(orgID, id),
    onSuccess: refresh,
  });
}

export function useCancelJob(orgID: string) {
  const refresh = useRefresh(orgID);
  return useMutation({
    mutationFn: (id: string) => jobsApi.cancel(orgID, id),
    onSuccess: refresh,
  });
}

export function usePauseQueue(orgID: string) {
  const refresh = useRefresh(orgID);
  return useMutation({
    mutationFn: (queue: string) => jobsApi.pause(orgID, queue),
    onSuccess: refresh,
  });
}

export function useResumeQueue(orgID: string) {
  const refresh = useRefresh(orgID);
  return useMutation({
    mutationFn: (queue: string) => jobsApi.resume(orgID, queue),
    onSuccess: refresh,
  });
}

export function useRunPeriodicJob(orgID: string) {
  const refresh = useRefresh(orgID);
  return useMutation({
    mutationFn: (kind: string) => jobsApi.runPeriodic(orgID, kind),
    onSuccess: refresh,
  });
}
