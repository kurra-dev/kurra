import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { RouterProvider, createRouter } from "@tanstack/react-router";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";

import { routeTree } from "./routeTree.gen";
import "./styles.css";

const queryClient = new QueryClient();

// Mirrors vite.config.ts's `base: "/dashboard/"` — the Go binary
// go:embeds and serves the built app under /dashboard/*, so the
// router's basepath has to match or every route 404s against the router
// (Vite still resolves asset URLs fine either way). Every route below is
// authored relative to this basepath (routes/index.tsx is "/", i.e.
// /dashboard/ in the browser), not prefixed with "dashboard" itself.
const router = createRouter({
  routeTree,
  basepath: "/dashboard",
  // Shared with every route's beforeLoad/loader — see
  // routes/_authenticated.tsx, which is the one place this gets read.
  context: { queryClient },
});

declare module "@tanstack/react-router" {
  interface Register {
    router: typeof router;
  }
}

const rootEl = document.getElementById("root");
if (!rootEl) {
  throw new Error("#root element not found");
}

createRoot(rootEl).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  </StrictMode>,
);
