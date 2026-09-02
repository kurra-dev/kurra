import { createFileRoute, redirect } from "@tanstack/react-router";

import {
  TerraformAuthorize,
  type TerraformAuthorizeSearch,
} from "@/screens/terraform-authorize";
import { api } from "@/lib/api";
import { meQueryKey } from "@/lib/auth";

function readSearchString(
  search: Record<string, unknown>,
  key: string,
): string {
  const v = search[key];
  return typeof v === "string" ? v : "";
}

// "/terraform-authorize" — /dashboard/terraform-authorize once basepath
// applies. Where internal/api/terraform_oauth.go's GET /oauth/terraform/
// authz (opened by `terraform login`/`tofu login`) redirects to — see
// that file's package doc. Deliberately not nested under
// /_authenticated: that layout wraps every real screen in AppShell (nav
// sidebar, topbar), which this one-off CLI confirmation has no use for.
// It does its own signed-in check instead, same shape as "/" itself —
// bounce through sign-in and back (?next=) rather than assuming one.
export const Route = createFileRoute("/terraform-authorize")({
  validateSearch: (
    search: Record<string, unknown>,
  ): TerraformAuthorizeSearch => ({
    redirect_uri: readSearchString(search, "redirect_uri"),
    state: readSearchString(search, "state"),
    client_id: readSearchString(search, "client_id"),
    code_challenge: readSearchString(search, "code_challenge"),
    code_challenge_method: readSearchString(search, "code_challenge_method"),
  }),
  beforeLoad: async ({ context, search }) => {
    try {
      const me = await context.queryClient.ensureQueryData({
        queryKey: meQueryKey,
        queryFn: api.me,
      });
      return { me };
    } catch {
      // Not signed in — bounce through sign-in and back. A client-side
      // redirect works here, unlike internal/githubauth's cookie-based
      // ?next= dance: both "/" and this route live in the same SPA
      // router, so there's no server round trip needed just to
      // preserve where we were headed. next still has to be the
      // browser-absolute path (/dashboard/...), not a router-relative
      // one — it's consumed as a full navigation (window.location.href)
      // by "/" itself if the visitor turns out to already be signed in,
      // and by internal/githubauth's CallbackHandler if they sign in via
      // GitHub.
      const next = `/dashboard/terraform-authorize?${new URLSearchParams(search).toString()}`;
      throw redirect({ to: "/", search: { next } });
    }
  },
  component: RouteComponent,
});

function RouteComponent() {
  const { me } = Route.useRouteContext();
  const search = Route.useSearch();
  return <TerraformAuthorize me={me} search={search} />;
}
