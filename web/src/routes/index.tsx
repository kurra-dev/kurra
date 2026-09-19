import { createFileRoute, redirect } from "@tanstack/react-router";

import { SignIn } from "@/screens/sign-in";
import { meQueryKey } from "@/lib/auth";
import { api } from "@/lib/api";

// isSafeNextPath mirrors internal/githubauth.isSafeRedirectPath — this
// route does its own full-navigation bounce for an already-signed-in
// visitor below, so ?next= needs the same "app-relative path only, never
// something that reads as absolute to a browser" check here too, not
// just wherever it's eventually handed off to (GitHub's redirect_uri,
// then internal/githubauth.CallbackHandler again).
function isSafeNextPath(raw: unknown): raw is string {
  return (
    typeof raw === "string" &&
    raw.startsWith("/") &&
    !raw.startsWith("//") &&
    !raw.includes("\\")
  );
}

// "/" — /dashboard/ once basepath applies. Also where GitHub OAuth (see
// internal/githubauth's postLoginRedirectPath) lands after a successful
// login, so this has to handle both an unauthenticated visitor (render
// sign-in) and an already-authenticated one bouncing straight through —
// to `next` if one was given (e.g. internal/api/terraform_oauth.go's
// login.v1 bridge sending an unauthenticated `terraform login` browser
// step through here and back), Search otherwise (the landing page —
// the old standalone Dashboard screen has been retired) — not sign-in a
// second time either way.
export const Route = createFileRoute("/")({
  validateSearch: (search: Record<string, unknown>): { next?: string } =>
    isSafeNextPath(search.next) ? { next: search.next } : {},
  beforeLoad: async ({ context, search }) => {
    try {
      await context.queryClient.ensureQueryData({
        queryKey: meQueryKey,
        queryFn: api.me,
      });
    } catch {
      return; // not signed in — render SignIn below
    }
    if (search.next) {
      // A full navigation, not redirect({ to: ... }): `next` is a raw
      // browser-absolute path (it has to survive round trips through
      // plain HTTP redirects — internal/githubauth's CallbackHandler,
      // possibly this same check on a later visit), not a
      // router-relative { to, search } pair, so it isn't something this
      // router's own client-side redirect can resolve directly even
      // when it happens to name one of this router's own routes (e.g.
      // /terraform-authorize).
      window.location.href = search.next;
      return;
    }
    throw redirect({ to: "/packages" });
  },
  component: RouteComponent,
});

function RouteComponent() {
  const { next } = Route.useSearch();
  return <SignIn next={next} />;
}
