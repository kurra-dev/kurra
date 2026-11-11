import { createFileRoute, redirect } from "@tanstack/react-router";

import { ensureMe, leaveToSignIn } from "../lib/guards";

// "/" is /dashboard/. Signed in: on to Search (/packages), the default page, or, for a session with no tenant (an
// organization role only), to Organization settings. Signed out: a FULL navigation to this app's sign-in page,
// carrying the requested URL as `next`.
export const Route = createFileRoute("/")({
  beforeLoad: async ({ context, location }) => {
    const me = await ensureMe(context.queryClient);
    if (!me) {
      leaveToSignIn(location.href);
      return;
    }
    if (me.tenant === null) throw redirect({ to: "/organization/settings" });
    throw redirect({ to: "/packages" });
  },
});
