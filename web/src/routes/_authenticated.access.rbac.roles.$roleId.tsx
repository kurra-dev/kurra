import { createFileRoute } from "@tanstack/react-router";

import { CustomRoleForm } from "@/screens/custom-role-form";

export const Route = createFileRoute("/_authenticated/access/rbac/roles/$roleId")({
  component: RouteComponent,
});

function RouteComponent() {
  const { roleId } = Route.useParams();
  return <CustomRoleForm roleId={roleId} />;
}
