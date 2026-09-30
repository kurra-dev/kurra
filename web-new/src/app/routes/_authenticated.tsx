import { createFileRoute, Outlet } from "@tanstack/react-router";

import { AuthProvider } from "../lib/auth";
import { ensureMe, leaveToSignIn } from "../lib/guards";
import { AppLayout } from "../layout/app-layout";

// Pathless layout: every real screen is a child, so all get the guard and the frame. The guard is UX
// only; the server's RBAC middleware is the real gate.
export const Route = createFileRoute("/_authenticated")({
  beforeLoad: async ({ context, location }) => {
    const me = await ensureMe(context.queryClient);
    if (!me) {
      leaveToSignIn(location.href);
      // Never resolves: the page is unloading, so no child route renders meanwhile.
      return new Promise<never>(() => {});
    }
    return { me };
  },
  component: AuthenticatedLayout,
});

function AuthenticatedLayout() {
  const { me } = Route.useRouteContext();
  return (
    <AuthProvider me={me}>
      <AppLayout>
        <Outlet />
      </AppLayout>
    </AuthProvider>
  );
}
