import { createFileRoute, redirect, useBlocker } from "@tanstack/react-router";

import type { NavigationBlocker } from "@/components/settings-inheritance";

import { requirePermission, requireTenant } from "../lib/guards";
import {
  Policies,
  prefetchPolicies,
  validatePoliciesSearch,
} from "../screens/policies";

// This tenant's policy. Permissions are enforced by the page and the API: the Compliance section is already hidden
// without governance:read (nav.ts), and a direct visit without it shows the 403 page. An old `?level=organization`
// link goes to Organization > Policies.
export const Route = createFileRoute("/_authenticated/compliance/policies")({
  validateSearch: validatePoliciesSearch,
  beforeLoad: ({ context, search }) => {
    if (search.level === "organization")
      throw redirect({ to: "/organization/policies", replace: true });
    const me = requireTenant(context.me);
    requirePermission(me, "governance:read", "compliance.policies");
    return { me };
  },
  loaderDeps: () => ({}),
  loader: ({ context }) =>
    prefetchPolicies(context.queryClient, context.me, "tenant"),
  component: RouteComponent,
});

// A thin wrapper handing plain props to Policies. The blocker always blocks: the form's guard lets a clean
// navigation straight through and asks only when there are unsaved changes.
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
  return <Policies level="tenant" navigationBlocker={navigationBlocker} />;
}
