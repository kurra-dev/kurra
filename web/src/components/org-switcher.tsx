import { useState } from "react";
import { Link } from "@tanstack/react-router";
import { Check, ChevronDown } from "lucide-react";
import { toast } from "sonner";

import { useAuth } from "@/lib/auth";
import { APIError } from "@/lib/api";
import { useMyOrganizations } from "@/lib/queries/org";
import { useMyTenantsInOrg, useSwitchTenant } from "@/lib/queries/tenant";
import { useCreateMyOrganizationOnboardingToken } from "@/lib/queries/account";
import { Skeleton } from "@/components/ui/skeleton";
import {
  DropdownMenu,
  DropdownMenuTrigger,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
} from "@/components/ui/dropdown-menu";

function initials(name: string): string {
  return name.slice(0, 2).toUpperCase();
}

// Matches OrgSwitcherOpen.dc.html — an anchored dropdown off the
// breadcrumb (replacing the old centered switcher-dialog.tsx modal),
// with two sections: every organization the caller belongs to, and
// every tenant of whichever org is currently highlighted in that list
// (defaulting to the caller's own current org). Selecting a different
// org only changes which org's tenants the second section shows —
// switching only actually happens on a tenant row, including into a
// tenant of a DIFFERENT org than the one this session is scoped to
// right now (see createTenantSessionHandler's doc: a real,
// independently-existing account in the target tenant is the only gate,
// regardless of organization).
export function OrgSwitcher() {
  const { me } = useAuth();
  const [open, setOpen] = useState(false);
  const [selectedOrgID, setSelectedOrgID] = useState(me.organization.id);
  const [error, setError] = useState<string | null>(null);

  const orgs = useMyOrganizations();
  const tenants = useMyTenantsInOrg(selectedOrgID);
  const switchTenant = useSwitchTenant();
  const createOrgToken = useCreateMyOrganizationOnboardingToken();

  const selectedOrg = orgs.data?.find((o) => o.id === selectedOrgID);

  function handleOpenChange(next: boolean) {
    setOpen(next);
    if (next) {
      setSelectedOrgID(me.organization.id);
      setError(null);
    }
  }

  function handleSelectTenant(tenantID: string) {
    if (tenantID === me.tenant.id && selectedOrgID === me.organization.id) {
      return;
    }
    setError(null);
    switchTenant.mutate(tenantID, {
      onSuccess: () => {
        // Virtually every cached query is tenant-scoped — a full reload
        // is the simplest way to guarantee nothing stale survives the
        // switch, same posture as signOut in lib/auth.tsx.
        window.location.href = "/dashboard/";
      },
      onError: (err) =>
        setError(
          err instanceof APIError ? err.message : "Couldn't switch tenants.",
        ),
    });
  }

  function handleCreateOrganization() {
    setError(null);
    createOrgToken.mutate(undefined, {
      onSuccess: ({ onboarding_token }) => {
        window.location.href = `/dashboard/onboarding?token=${encodeURIComponent(onboarding_token)}`;
      },
      onError: (err) =>
        toast.error(
          err instanceof APIError
            ? err.message
            : "Couldn't start creating an organization.",
        ),
    });
  }

  return (
    <DropdownMenu open={open} onOpenChange={handleOpenChange}>
      <DropdownMenuTrigger asChild>
        <button
          type="button"
          className="flex min-w-0 items-center gap-1.5 truncate rounded-[var(--radius)] px-2 py-1 text-sm text-text-muted hover:bg-surface-alt"
        >
          <span className="truncate">{me.organization.name}</span>{" "}
          <span aria-hidden="true">/</span>{" "}
          <b className="truncate font-semibold text-text">
            {me.tenant.name}
          </b>
          <ChevronDown className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
        </button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start" className="w-80">
        {error && (
          <p className="px-2.5 pb-1.5 text-xs text-danger" role="alert">
            {error}
          </p>
        )}

        <DropdownMenuLabel>Organization</DropdownMenuLabel>
        {orgs.isLoading && (
          <div className="px-2.5 py-1.5">
            <Skeleton className="h-9 w-full" />
          </div>
        )}
        {orgs.data?.map((org) => {
          const current = org.id === me.organization.id;
          const highlighted = org.id === selectedOrgID;
          return (
            <DropdownMenuItem
              key={org.id}
              onSelect={(e) => {
                e.preventDefault();
                setSelectedOrgID(org.id);
              }}
              className={highlighted ? "bg-surface-alt" : undefined}
            >
              <span className="flex h-[26px] w-[26px] shrink-0 items-center justify-center rounded-[6px] bg-accent-soft text-[10px] font-bold text-accent">
                {initials(org.name)}
              </span>
              <span className="min-w-0 flex-1 truncate text-sm font-medium">
                {org.name}
              </span>
              {current && (
                <Check
                  className="h-3.5 w-3.5 shrink-0 text-accent"
                  aria-hidden="true"
                />
              )}
            </DropdownMenuItem>
          );
        })}

        <DropdownMenuSeparator />

        <DropdownMenuLabel>
          Tenant in {selectedOrg?.name ?? "…"}
        </DropdownMenuLabel>
        {tenants.isLoading && (
          <div className="px-2.5 py-1.5">
            <Skeleton className="h-9 w-full" />
          </div>
        )}
        {tenants.data?.length === 0 && !tenants.isLoading && (
          <p className="px-2.5 py-1.5 text-xs text-text-muted">
            No tenants there yet.
          </p>
        )}
        {tenants.data?.map((tenant) => {
          const current =
            tenant.id === me.tenant.id && selectedOrgID === me.organization.id;
          return (
            <DropdownMenuItem
              key={tenant.id}
              disabled={switchTenant.isPending}
              onSelect={() => handleSelectTenant(tenant.id)}
            >
              <span className="flex h-[26px] w-[26px] shrink-0 items-center justify-center rounded-[5px] bg-surface-sunken text-[10px] font-bold text-text-muted">
                {initials(tenant.name)}
              </span>
              <span className="min-w-0 flex-1 truncate text-sm font-medium">
                {tenant.name}
              </span>
              {current && (
                <Check
                  className="h-3.5 w-3.5 shrink-0 text-accent"
                  aria-hidden="true"
                />
              )}
            </DropdownMenuItem>
          );
        })}

        <DropdownMenuSeparator />

        <DropdownMenuItem asChild>
          <Link to="/organization/tenants" onClick={() => setOpen(false)}>
            Manage tenants →
          </Link>
        </DropdownMenuItem>
        <DropdownMenuItem
          disabled={createOrgToken.isPending}
          onSelect={handleCreateOrganization}
        >
          {createOrgToken.isPending
            ? "Starting…"
            : "+ Create Organization"}
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
