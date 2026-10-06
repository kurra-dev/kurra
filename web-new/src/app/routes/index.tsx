import { createFileRoute, redirect } from "@tanstack/react-router";

import { ensureMe, leaveToSignIn } from "../lib/guards";

// "/" is /dashboard-new/. Signed in: on to Search (/packages), the default page. Signed out: a FULL
// navigation to this app's sign-in page, carrying the requested URL as `next`.
export const Route = createFileRoute("/")({
  beforeLoad: async ({ context, location }) => {
    if (!(await ensureMe(context.queryClient))) {
      leaveToSignIn(location.href);
      return;
    }
    throw redirect({ to: "/packages" });
  },
});
