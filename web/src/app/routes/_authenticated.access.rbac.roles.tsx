import { createFileRoute, useBlocker } from "@tanstack/react-router";
import { useEffect, useMemo, useRef } from "react";

import type { NavigationBlocker } from "@/components/create-edit-form";

import { requireTenant } from "../lib/guards";
import { Roles, validateRolesSearch } from "../screens/roles";

// role (selected id), q (search), form (new | edit) and from (duplicate source) are all optional: the bare route shows
// the first role. Gating mirrors the nav entry: the custom_roles entitlement, plus roles:read and roles:write checked
// by the page and the API.
export const Route = createFileRoute("/_authenticated/access/rbac/roles")({
  validateSearch: validateRolesSearch,
  beforeLoad: ({ context }) => ({ me: requireTenant(context.me) }),
  component: RouteComponent,
});

type Subscriber = {
  shouldBlock: () => boolean;
  onBlocked: (proceed: () => void, stay: () => void) => void;
};

// A thin wrapper handing plain props to Roles. Selecting a role or opening the form pushes a history entry (Back undoes
// it); typing in the search box replaces it. The blocker always blocks: the form's guard lets a clean navigation straight
// through and asks only when there are unsaved changes.
function RouteComponent() {
  const search = Route.useSearch();
  const navigate = Route.useNavigate();
  const subscriber = useRef<Subscriber | null>(null);
  // Closing the form from its own Cancel (already confirmed) must not ask again.
  const closing = useRef(false);
  const blocker = useBlocker({
    shouldBlockFn: () =>
      !closing.current && (subscriber.current?.shouldBlock() ?? false),
    withResolver: true,
    enableBeforeUnload: () => subscriber.current?.shouldBlock() ?? false,
  });
  useEffect(() => {
    if (blocker.status === "blocked")
      subscriber.current?.onBlocked(blocker.proceed, blocker.reset);
  }, [blocker]);
  const navigationBlocker = useMemo<NavigationBlocker>(
    () => ({
      subscribe: (shouldBlock, onBlocked) => {
        const mine = { shouldBlock, onBlocked };
        subscriber.current = mine;
        return () => {
          if (subscriber.current === mine) subscriber.current = null;
        };
      },
    }),
    [],
  );
  return (
    <Roles
      search={search}
      navigationBlocker={navigationBlocker}
      onSearchChange={(patch, options) => {
        closing.current = "form" in patch && patch.form === undefined;
        void Promise.resolve(
          navigate({
            search: (prev) => ({ ...prev, ...patch }),
            replace: options?.replace,
          }),
        ).finally(() => {
          closing.current = false;
        });
      }}
    />
  );
}
