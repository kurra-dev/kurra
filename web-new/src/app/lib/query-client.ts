import { MutationCache, QueryCache, QueryClient } from "@tanstack/react-query";

import { isUnauthorized } from "./api";
import { meQueryKey } from "./auth";
import { goToSignIn } from "./paths";

// A 401 from any screen's query or mutation means the session ended: full navigation to sign-in,
// returning here afterwards. The identity query is skipped: the route guards own its 401.
export function createQueryClient(): QueryClient {
  return new QueryClient({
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
