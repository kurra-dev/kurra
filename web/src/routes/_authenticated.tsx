import { createFileRoute, Outlet, redirect } from "@tanstack/react-router";

import { meQueryKey } from "@/lib/auth";
import { api } from "@/lib/api";
import { AuthProvider } from "@/lib/auth";
import { AppShell } from "@/components/app-shell";

// Pathless layout route (the "_" prefix adds no URL segment) — every
// real screen (dashboard, upstreams, ...) is a child of this one, so
// they all get the auth guard and the AppShell for free. The guard
// itself is UX only, not a security boundary — the server's RBAC
// middleware is unchanged and is the only real gate. See
// the frontend plan §7.
export const Route = createFileRoute("/_authenticated")({
  beforeLoad: async ({ context }) => {
    try {
      const me = await context.queryClient.ensureQueryData({
        queryKey: meQueryKey,
        queryFn: api.me,
      });
      return { me };
    } catch {
      throw redirect({ to: "/" });
    }
  },
  component: AuthenticatedLayout,
});

function AuthenticatedLayout() {
  const { me } = Route.useRouteContext();
  return (
    <AuthProvider me={me}>
      <AppShell>
        <Outlet />
      </AppShell>
    </AuthProvider>
  );
}
