import { createFileRoute } from "@tanstack/react-router";

import { Onboarding } from "@/screens/onboarding";

function readSearchString(search: Record<string, unknown>, key: string): string {
  const v = search[key];
  return typeof v === "string" ? v : "";
}

// "/onboarding" — /dashboard/onboarding once basepath applies. Where
// internal/api/router.go's GitHub OAuth callback redirects a signed-out
// browser with no organization membership at all — see
// internal/githubauth.ErrOnboardingRequired's doc. Deliberately not
// nested under /_authenticated (same reasoning as terraform-authorize's
// own route): there's no session to check here at all, the token itself
// is this screen's only authority.
export const Route = createFileRoute("/onboarding")({
  validateSearch: (search: Record<string, unknown>) => ({
    token: readSearchString(search, "token"),
  }),
  component: RouteComponent,
});

function RouteComponent() {
  const { token } = Route.useSearch();
  return <Onboarding token={token} />;
}
