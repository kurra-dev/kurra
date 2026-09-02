import { createRootRouteWithContext, Outlet } from "@tanstack/react-router";
import type { QueryClient } from "@tanstack/react-query";

import { Toaster } from "@/components/ui/sonner";
import { NotFound } from "@/screens/not-found";

// queryClient is shared with every route's beforeLoad/loader — see
// main.tsx's createRouter({ context: { queryClient } }) and
// routes/_authenticated.tsx, the one route that actually reads it.
interface RouterContext {
  queryClient: QueryClient;
}

export const Route = createRootRouteWithContext<RouterContext>()({
  component: RootLayout,
  // Any URL that matches nothing in the route tree (e.g. /dashboard/blah) —
  // see screens/not-found.tsx's doc for why this is the thing that
  // actually decides what a bad URL shows, not a server-side 404.
  notFoundComponent: NotFound,
});

function RootLayout() {
  return (
    <>
      <Outlet />
      <Toaster />
    </>
  );
}
