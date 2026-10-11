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

// A 401 from any screen's query or mutation means the session ended: full navigation to sign-in,
// returning here afterwards. The identity query is skipped: the route guards own its 401.
export function createQueryClient(): QueryClient {
  return new QueryClient({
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
      onError: (error) => {
        if (isUnauthorized(error)) goToSignIn();
      },
    }),
  });
}
