import { createFileRoute } from "@tanstack/react-router";

import { SelectOrganization } from "@/screens/select-organization";

function readSearchString(search: Record<string, unknown>, key: string): string {
  const v = search[key];
  return typeof v === "string" ? v : "";
}

// "/select-organization" — /dashboard/select-organization once basepath
// applies. Where internal/api/router.go's GitHub OAuth callback
// redirects a returning identity whose user belongs to more than one
// organization — see internal/githubauth.ErrSelectOrganizationRequired's
// doc. Deliberately not nested under /_authenticated, same reasoning as
// onboarding's own route: no session exists yet, the token is this
// screen's only authority.
export const Route = createFileRoute("/select-organization")({
  validateSearch: (search: Record<string, unknown>) => ({
    token: readSearchString(search, "token"),
  }),
  component: RouteComponent,
});

function RouteComponent() {
  const { token } = Route.useSearch();
  return <SelectOrganization token={token} />;
}
