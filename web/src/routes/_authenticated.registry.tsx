import { createFileRoute } from "@tanstack/react-router";

import { RegistryLayout } from "@/screens/registry-layout";

// Layout route for /registry and its children (upstreams, credentials,
// bucket, access) — see screens/registry-layout.tsx's own doc.
export const Route = createFileRoute("/_authenticated/registry")({
  component: RegistryLayout,
});
