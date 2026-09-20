import type { ReactElement } from "react";
import { render } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";

import { AuthProvider } from "@/lib/auth";
import type { Me } from "@/lib/types";

export const mockMe: Me = {
  user_id: "u1",
  role: "admin",
  // A real admin has every permission; only the handful gating
  // something a test might exercise (app-shell.tsx's nav,
  // screens/package-detail's SBOM retry button) are listed here rather than
  // the full 35-key catalog.
  permissions: [
    "governance:read",
    "governance:write",
    "org_memberships:write",
    "org_tenants:read",
    "sbom:retry",
    "tokens:write",
    "users:write",
    "sessions:revoke",
    "roles:write",
    "organizations:write",
  ],
  tenant: {
    id: "t1",
    name: "Production",
    slug: "production",
    max_upstreams: 10,
  },
  organization: { id: "org1", name: "Acme Corp", slug: "acme" },
};

// renderWithProviders wraps a screen with the same providers
// routes/_authenticated.tsx supplies in the real app (QueryClientProvider
// + AuthProvider), since every authenticated screen calls useAuth()
// internally rather than taking props.
export function renderWithProviders(
  ui: ReactElement,
  { me = mockMe }: { me?: Me } = {},
) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <AuthProvider me={me}>{ui}</AuthProvider>
    </QueryClientProvider>,
  );
}
