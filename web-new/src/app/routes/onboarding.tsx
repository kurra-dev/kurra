import { createFileRoute } from "@tanstack/react-router";

import { Onboarding } from "../screens/onboarding";

// /dashboard-new/onboarding?token=... Where the GitHub sign-in sends a browser that has no session yet. Outside
// the `_authenticated` layout on purpose: there is nothing to guard and no app frame to show. The signed token in
// the address is this page's only authority.
export const Route = createFileRoute("/onboarding")({
  validateSearch: (search: Record<string, unknown>) => ({
    token: typeof search["token"] === "string" ? search["token"] : "",
  }),
  component: RouteComponent,
});

function RouteComponent() {
  const { token } = Route.useSearch();
  return <Onboarding token={token} />;
}
