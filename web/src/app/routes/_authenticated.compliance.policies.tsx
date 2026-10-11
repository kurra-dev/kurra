import { createFileRoute, useBlocker } from "@tanstack/react-router";

import type { NavigationBlocker } from "@/components/settings-inheritance";

import { requirePermission } from "../lib/guards";
import {
  Policies,
  prefetchPolicies,
  validatePoliciesSearch,
} from "../screens/policies";

// `level` picks tenant (default) or organization policy. Permissions are enforced by the page and the API:
// the Compliance section is already hidden without governance:read (nav.ts), and
// a direct visit without it shows the 403 page.
export const Route = createFileRoute("/_authenticated/compliance/policies")({
  beforeLoad: ({ context }) =>
    requirePermission(context.me, "governance:read", "compliance.policies"),
  validateSearch: validatePoliciesSearch,
  // The level only picks which of the settings read here the page shows; switching it must not read them again.
  loaderDeps: () => ({}),
  loader: ({ context }) => prefetchPolicies(context.queryClient, context.me),
  component: RouteComponent,
});

// A thin wrapper handing plain props to Policies. The blocker always blocks: the form's guard lets a clean
// navigation straight through and asks only when there are unsaved changes (including a level switch).
function RouteComponent() {
  const search = Route.useSearch();
  const navigate = Route.useNavigate();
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
    <Policies
      search={search}
      navigationBlocker={navigationBlocker}
      onSearchChange={(patch) =>
        navigate({ search: (prev) => ({ ...prev, ...patch }) })
      }
    />
  );
}
