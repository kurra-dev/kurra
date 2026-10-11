import {
  createRootRouteWithContext,
  Outlet,
  useLocation,
} from "@tanstack/react-router";
import type { QueryClient } from "@tanstack/react-query";

import { DesignSystemProviders } from "../providers";
import { RootNotFound } from "../screens/error-pages";

// Shared with every route's beforeLoad and loader (see router.ts).
interface RouterContext {
  queryClient: QueryClient;
}

export const Route = createRootRouteWithContext<RouterContext>()({
  component: RootLayout,
  // Any URL that matches no route: the router decides what a bad URL shows, not a server 404.
  notFoundComponent: RootNotFound,
});

function RootLayout() {
  const pathname = useLocation({ select: (l) => l.pathname });
  return (
    <DesignSystemProviders pathname={pathname}>
      <Outlet />
    </DesignSystemProviders>
  );
}
