import { createFileRoute, redirect } from "@tanstack/react-router";

import { SignIn } from "@/screens/sign-in";
import { meQueryKey } from "@/lib/auth";
import { api } from "@/lib/api";

// "/" — /app/ once basepath applies. Also where GitHub OAuth (see
// internal/githubauth's postLoginRedirectPath) lands after a successful
// login, so this has to handle both an unauthenticated visitor (render
// sign-in) and an already-authenticated one bouncing straight through to
// the dashboard, not sign-in a second time.
export const Route = createFileRoute("/")({
  beforeLoad: async ({ context }) => {
    try {
      await context.queryClient.ensureQueryData({
        queryKey: meQueryKey,
        queryFn: api.me,
      });
    } catch {
      return; // not signed in — render SignIn below
    }
    throw redirect({ to: "/dashboard" });
  },
  component: SignIn,
});
