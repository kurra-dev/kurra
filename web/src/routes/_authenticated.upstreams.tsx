import { createFileRoute, Outlet } from "@tanstack/react-router";

// Pathless-in-effect layout for /upstreams and its children (only
// /upstreams/new today) — mirrors _authenticated.tsx's own
// layout-route-with-Outlet shape. The list view lives in
// _authenticated.upstreams.index.tsx: without that split, this route's
// component *is* /upstreams, and a child route like .new has nowhere to
// render — it updates the URL but never appears, since nothing here
// renders an <Outlet/>.
export const Route = createFileRoute("/_authenticated/upstreams")({
  component: Outlet,
});
