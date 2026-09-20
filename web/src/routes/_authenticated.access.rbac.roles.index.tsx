import { createFileRoute } from "@tanstack/react-router";

import { CustomRoles } from "@/screens/custom-roles";

export const Route = createFileRoute("/_authenticated/access/rbac/roles/")({
  component: CustomRoles,
});
