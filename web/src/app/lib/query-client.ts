import { MutationCache, QueryCache, QueryClient } from "@tanstack/react-query";

import { APIError, isAbort, isUnauthorized } from "./api";
import { meQueryKey } from "./auth";
import { goToSignIn } from "./paths";

/** How long fetched data counts as fresh: a mount or a focus inside this window shows it without asking again. */
export const DEFAULT_STALE_TIME_MS = 30_000;
/** The pause before the one retry. */
export const RETRY_DELAY_MS = 400;

/**
 * The retry rule for every query: once, for a server error or a request that got no answer. A 4xx will not change
 * (so the error state shows at once), and an abort is the caller's choice, not a failure.
 */
export function retryPolicy(failureCount: number, error: unknown): boolean {
  if (isAbort(error)) return false;
  if (error instanceof APIError && error.status < 500) return false;
  return failureCount < 1;
}

/** Key prefix of the tenant's menu counts. Any successful mutation refreshes them, since most of what is counted is what pages change. */
export const TENANT_COUNTS_KEY = "tenant-counts";

// A 401 from any screen's query or mutation means the session ended: full navigation to sign-in,
// returning here afterwards. The identity query is skipped: the route guards own its 401.
export function createQueryClient(): QueryClient {
  const client: QueryClient = new QueryClient({
    defaultOptions: {
      queries: {
        staleTime: DEFAULT_STALE_TIME_MS,
        retry: retryPolicy,
        retryDelay: RETRY_DELAY_MS,
      },
    },
    queryCache: new QueryCache({
      onError: (error, query) => {
        if (query.queryKey[0] === meQueryKey[0]) return;
        if (isUnauthorized(error)) goToSignIn();
      },
    }),
    mutationCache: new MutationCache({
      onSuccess: () => {
        void client.invalidateQueries({ queryKey: [TENANT_COUNTS_KEY] });
      },
      onError: (error) => {
        if (isUnauthorized(error)) goToSignIn();
      },
    }),
  });
  return client;
}
