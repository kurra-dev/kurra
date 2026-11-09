import { createFileRoute, useBlocker } from "@tanstack/react-router";

import type { NavigationBlocker } from "@/components/settings-inheritance";

import { Policies, prefetchPolicies } from "../screens/policies";

// The organization's policy, the minimums every tenant inherits. No route guard: without org_settings:read and
// org_tenants:read the page shows its own no-access state, which says where organization access comes from.
export const Route = createFileRoute("/_authenticated/organization/policies")({
  loader: ({ context }) =>
    prefetchPolicies(context.queryClient, context.me, "organization"),
  component: RouteComponent,
});

// The blocker always blocks: the form's guard lets a clean navigation straight through and asks only when there
// are unsaved changes.
function RouteComponent() {
  const blocker = useBlocker({
    shouldBlockFn: () => true,
    withResolver: true,
    enableBeforeUnload: false,
  });
  const navigationBlocker: NavigationBlocker = {
    state: blocker.status === "blocked" ? "blocked" : "unblocked",
    ...(blocker.status === "blocked"
      ? { proceed: blocker.proceed, reset: blocker.reset }
      : {}),
  };
  return (
    <Policies level="organization" navigationBlocker={navigationBlocker} />
  );
}
