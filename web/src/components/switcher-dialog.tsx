import { useState } from "react";
import { Check } from "lucide-react";

import { useAuth } from "@/lib/auth";
import { APIError } from "@/lib/api";
import { useMyTenantsInOrg, useSwitchTenant } from "@/lib/queries/tenant";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { Alert, AlertDescription } from "@/components/ui/alert";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogDescription,
} from "@/components/ui/dialog";

// Backed by GET /api/v1/organizations/{org_id}/tenants/mine — every
// tenant of the caller's own organization where they have an account
// (matched server-side by email, never client-supplied). Picking a
// different tenant calls POST /api/v1/tenants/{tenant_id}/sessions,
// which re-scopes the browser session and revokes the old one — see
// internal/api/tenant_sessions.go's createTenantSessionHandler. Cross-
// org switching isn't offered here at all: that's a separate, undecided
// product question (see components/switcher-dialog.tsx's git history).
export function SwitcherDialog({
  open,
  onOpenChange,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const { me } = useAuth();
  const tenants = useMyTenantsInOrg(me.organization.id);
  const switchTenant = useSwitchTenant();
  const [query, setQuery] = useState("");
  const [error, setError] = useState<string | null>(null);

  const filtered = (tenants.data ?? []).filter(
    (t) => query === "" || t.name.toLowerCase().includes(query.toLowerCase()),
  );

  function handleSelect(tenantID: string) {
    setError(null);
    switchTenant.mutate(tenantID, {
      onSuccess: () => {
        // Virtually every cached query is tenant-scoped — a full
        // reload is the simplest way to guarantee nothing stale
        // survives the switch, same posture as signOut in lib/auth.tsx.
        window.location.href = "/dashboard/";
      },
      onError: (err) =>
        setError(
          err instanceof APIError ? err.message : "Couldn't switch tenants.",
        ),
    });
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent aria-label="Switch tenant">
        <DialogHeader>
          <DialogTitle>Switch tenant</DialogTitle>
          <DialogDescription>{me.organization.name}</DialogDescription>
        </DialogHeader>
        {error && (
          <Alert variant="destructive">
            <AlertDescription role="alert">{error}</AlertDescription>
          </Alert>
        )}
        <Input
          placeholder="Search tenants…"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          aria-label="Search tenants"
        />
        <div className="mt-3 max-h-72 space-y-0.5 overflow-y-auto">
          {tenants.isLoading && <Skeleton className="h-9 w-full" />}
          {filtered.map((tenant) => {
            const current = tenant.id === me.tenant.id;
            return (
              <button
                key={tenant.id}
                type="button"
                disabled={current || switchTenant.isPending}
                onClick={() => handleSelect(tenant.id)}
                className="flex w-full items-center gap-2 rounded-[var(--radius)] px-2.5 py-2 text-left text-sm text-text hover:bg-surface-alt disabled:cursor-default disabled:opacity-100 enabled:cursor-pointer"
              >
                <Check
                  className={`h-3.5 w-3.5 ${current ? "opacity-100 text-accent" : "opacity-0"}`}
                  aria-hidden="true"
                />
                {tenant.name}
                {current && (
                  <span className="ml-auto text-xs text-text-muted">
                    Current
                  </span>
                )}
              </button>
            );
          })}
        </div>
      </DialogContent>
    </Dialog>
  );
}
