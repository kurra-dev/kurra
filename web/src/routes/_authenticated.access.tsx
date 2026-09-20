import { createFileRoute } from "@tanstack/react-router";

import { AccessLayout } from "@/screens/access-layout";

// Layout route for /access and its children (users, tokens, rbac) — see
// screens/access-layout.tsx's own doc.
export const Route = createFileRoute("/_authenticated/access")({
  component: AccessLayout,
});
