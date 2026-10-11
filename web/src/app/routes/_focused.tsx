import { createFileRoute, Outlet } from "@tanstack/react-router";

import { AuthProvider } from "../lib/auth";
import { ensureMe, leaveToSignIn } from "../lib/guards";

// Pathless layout for a focused task page: the same sign-in guard as `_authenticated`, but no app frame (no
// sidebar, no top bar). The page keeps its full address, search included, through sign-in. The guard is UX only;
// the server is the real gate.
export const Route = createFileRoute("/_focused")({
  beforeLoad: async ({ context, location }) => {
    const me = await ensureMe(context.queryClient);
    if (!me) {
      leaveToSignIn(location.href);
      // Never resolves: the page is unloading, so no child route renders meanwhile.
      return new Promise<never>(() => {});
    }
    return { me };
  },
  component: FocusedLayout,
});

function FocusedLayout() {
  const { me } = Route.useRouteContext();
  return (
    <AuthProvider me={me}>
      <Outlet />
    </AuthProvider>
  );
}
