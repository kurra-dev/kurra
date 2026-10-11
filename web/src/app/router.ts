import { createRouter, type RouterHistory } from "@tanstack/react-router";
import type { QueryClient } from "@tanstack/react-query";

import { routeTree } from "./routeTree.gen";
import { APP_BASE } from "./lib/paths";
import { NotFoundRoute, RouteError } from "./screens/error-pages";

// basepath mirrors vite.app.config.ts `base` and the Go server's mount. Routes are authored relative to it.
export function createAppRouter(
  queryClient: QueryClient,
  history?: RouterHistory,
) {
  return createRouter({
    routeTree,
    history,
    basepath: APP_BASE,
    context: { queryClient },
    // Hovering or focusing a link starts its route's code and first request; the query cache owns freshness, so the
    // router keeps no loader data of its own.
    defaultPreload: "intent",
    defaultPreloadStaleTime: 0,
    // Errors and unmatched addresses become status pages: in the frame below the authenticated layout, bare above it.
    defaultErrorComponent: RouteError,
    defaultNotFoundComponent: NotFoundRoute,
  });
}

declare module "@tanstack/react-router" {
  interface Register {
    router: ReturnType<typeof createAppRouter>;
  }
}
