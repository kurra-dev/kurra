import { createFileRoute } from "@tanstack/react-router";

import { RBAC } from "@/screens/rbac";

export const Route = createFileRoute("/_authenticated/access/rbac/")({
  component: RBAC,
});
