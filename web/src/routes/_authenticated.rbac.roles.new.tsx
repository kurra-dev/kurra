import { createFileRoute } from "@tanstack/react-router";

import { CustomRoleForm } from "@/screens/custom-role-form";

export const Route = createFileRoute("/_authenticated/rbac/roles/new")({
  component: CustomRoleForm,
});
