import { createFileRoute, useNavigate } from "@tanstack/react-router";

import { requireTenant } from "../lib/guards";
import {
  TenantSigningKeys,
  validateTenantSigningKeysSearch,
} from "../screens/tenant-signing-keys";

// The keys the tenant has registered across all its registries. `key` (a fingerprint) opens that key's drawer: search state on
// this one path, because a pathname change closes every open overlay (OVS-16). Reading needs registries:admin, which the page
// and the API check.
export const Route = createFileRoute("/_authenticated/registry/signing-keys")({
  validateSearch: validateTenantSigningKeysSearch,
  beforeLoad: ({ context }) => ({ me: requireTenant(context.me) }),
  component: RouteComponent,
});

// A thin wrapper handing plain props to the screen. Opening a key pushes a history entry (Back closes it); closing replaces it.
function RouteComponent() {
  const search = Route.useSearch();
  const navigate = useNavigate({ from: Route.fullPath });
  return (
    <TenantSigningKeys
      search={search}
      onSearchChange={(patch, options) =>
        void navigate({
          search: (prev) => ({ ...prev, ...patch }),
          replace: options?.replace,
        })
      }
    />
  );
}
