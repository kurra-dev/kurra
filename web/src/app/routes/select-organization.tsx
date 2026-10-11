import { useCallback } from "react";
import { createFileRoute, useNavigate } from "@tanstack/react-router";

import { SelectOrganization } from "../screens/select-organization";

// /dashboard/select-organization?token=... Where the GitHub sign-in sends a person who belongs to several
// organizations. Outside the `_authenticated` layout on purpose: no session exists yet, so there is nothing to guard
// and no app frame to show. The signed token in the address is this page's only authority; the page keeps it in
// memory and this route replaces the history entry with the same address minus the token.
export const Route = createFileRoute("/select-organization")({
  validateSearch: (search: Record<string, unknown>) => ({
    token:
      typeof search["token"] === "string" && search["token"] !== ""
        ? search["token"]
        : undefined,
  }),
  component: RouteComponent,
});

function RouteComponent() {
  const { token } = Route.useSearch();
  const navigate = useNavigate();
  const stripToken = useCallback(() => {
    void navigate({
      to: "/select-organization",
      search: { token: undefined },
      replace: true,
    });
  }, [navigate]);
  return <SelectOrganization token={token ?? ""} onTokenRead={stripToken} />;
}
