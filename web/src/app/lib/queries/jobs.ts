// Organization > Background jobs queries (internal/api/jobs.go). Every key sits under ["org-jobs", orgID], so a write
// refreshes the queues, the list, the periodic jobs and an open job at once.
import {
  keepPreviousData,
  queryOptions,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";

import { request } from "../api";
import { queryString } from "../query-string";
import type {
  Job,
  JobFilters,
  JobKind,
  JobQueue,
  JobScoped,
  JobsPage,
  PeriodicJob,
} from "../types-jobs";

const MINUTE = 60 * 1000;

const base = (orgID: string) => `/api/v1/organizations/${orgID}`;

export const jobsApi = {
  queues: (orgID: string, signal?: AbortSignal) =>
    request<JobScoped<JobQueue[]>>(
      "GET",
      `${base(orgID)}/job-queues`,
      undefined,
      { signal },
    ),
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
  kinds: (orgID: string, signal?: AbortSignal) =>
    request<JobScoped<JobKind[]>>(
      "GET",
      `${base(orgID)}/job-kinds`,
      undefined,
      { signal },
    ),
  list: (
    orgID: string,
    filters: JobFilters,
    page: { cursor?: string; limit?: number },
    signal?: AbortSignal,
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
      undefined,
      { signal },
    ),
  get: (orgID: string, id: string, signal?: AbortSignal) =>
    request<Job>(
      "GET",
      `${base(orgID)}/jobs/${encodeURIComponent(id)}`,
      undefined,
      { signal },
    ),
  retry: (orgID: string, id: string) =>
    request<Job>("POST", `${base(orgID)}/jobs/${encodeURIComponent(id)}/retry`),
  cancel: (orgID: string, id: string) =>
    request<Job>(
      "POST",
      `${base(orgID)}/jobs/${encodeURIComponent(id)}/cancel`,
    ),
  periodic: (orgID: string, signal?: AbortSignal) =>
    request<JobScoped<PeriodicJob[]>>(
      "GET",
      `${base(orgID)}/periodic-jobs`,
      undefined,
      { signal },
    ),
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

/** Queue counts move, so they are as fresh as the default allows and refetch on focus once it passes. */
export function useJobQueues(orgID: string, enabled = true) {
  return useQuery({
    queryKey: jobKeys.queues(orgID),
    queryFn: ({ signal }) => jobsApi.queues(orgID, signal),
    enabled,
  });
}

export function useJobKinds(orgID: string, enabled = true) {
  return useQuery({
    queryKey: jobKeys.kinds(orgID),
    queryFn: ({ signal }) => jobsApi.kinds(orgID, signal),
    staleTime: 5 * MINUTE,
    enabled,
  });
}

export function usePeriodicJobs(orgID: string, enabled = true) {
  return useQuery({
    queryKey: jobKeys.periodic(orgID),
    queryFn: ({ signal }) => jobsApi.periodic(orgID, signal),
    enabled,
  });
}

/** One page of jobs, as the page reads it and as the route starts it. */
export const jobsListOptions = (
  orgID: string,
  filters: JobFilters,
  cursor: string | undefined,
  limit: number,
) =>
  queryOptions({
    queryKey: jobKeys.list(orgID, filters, cursor, limit),
    queryFn: ({ signal }) =>
      jobsApi.list(orgID, filters, { cursor, limit }, signal),
    placeholderData: keepPreviousData,
  });

/** One page of jobs, newest first. The cursor only moves forward; the last page shows while the next loads. */
export function useJobs(
  orgID: string,
  filters: JobFilters,
  cursor: string | undefined,
  limit: number,
  enabled = true,
) {
  return useQuery({
    ...jobsListOptions(orgID, filters, cursor, limit),
    enabled,
  });
}

export function useJob(orgID: string, id: string | undefined, enabled = true) {
  return useQuery({
    queryKey: jobKeys.job(orgID, id ?? ""),
    queryFn: ({ signal }) => jobsApi.get(orgID, id ?? "", signal),
    enabled: enabled && id !== undefined,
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
