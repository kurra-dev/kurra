import { useState } from "react";
import { toast } from "sonner";

import { useOrgMembers, useGrantTenantMember } from "@/lib/queries/org-tenants";
import { APIError } from "@/lib/api";
import { ROLES, type Tenant } from "@/lib/types";
import { EmptyState } from "@/components/empty-state";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { Alert, AlertDescription } from "@/components/ui/alert";
import {
  Select,
  SelectTrigger,
  SelectValue,
  SelectContent,
  SelectItem,
} from "@/components/ui/select";

// OrgMemberPicker lists every other org member (across the org's other
// tenants) who doesn't already have access to `tenant`, each with a role
// picker — granting upserts a tenant-scoped User row + membership for
// them (see api.organizations.grantTenantMember/
// grantOrgTenantMemberHandler's doc) without needing their GitHub login
// or a separate invite-and-wait round trip, since they're already a
// known identity somewhere in this org. A brand-new-to-the-org person
// still goes through the tenant's own Users/RBAC screen (GitHub invite,
// or a directory stub) — this is specifically the "I already recognize
// this person from another tenant" shortcut.
//
// Shared by screens/tenants.tsx (the post-creation "add members?" dialog
// step) and screens/tenant-settings.tsx (a tenant's own persistent
// Members section) — same list/grant logic either way, just different
// surrounding chrome (a Dialog vs. a Card section).
export function OrgMemberPicker({
  orgID,
  tenant,
}: {
  orgID: string;
  tenant: Pick<Tenant, "id" | "name">;
}) {
  const members = useOrgMembers(orgID);
  const grant = useGrantTenantMember(orgID);
  const [error, setError] = useState<string | null>(null);
  const [roleByEmail, setRoleByEmail] = useState<Record<string, string>>({});
  const [busyEmail, setBusyEmail] = useState<string | null>(null);

  // Already-a-member-of-this-tenant rows drop out on their own once the
  // grant below invalidates this query and it refetches with the new
  // membership included.
  const candidates = (members.data ?? []).filter(
    (m) => !m.tenants.some((t) => t.tenant_id === tenant.id),
  );

  function handleGrant(email: string) {
    const role = roleByEmail[email];
    if (!role) {
      setError(`Pick a role for ${email} first.`);
      return;
    }
    setError(null);
    setBusyEmail(email);
    grant.mutate(
      { tenantID: tenant.id, email, role },
      {
        onSuccess: () => {
          toast.success(`Granted ${email} ${role} on ${tenant.name}`);
          setBusyEmail(null);
        },
        onError: (err) => {
          setBusyEmail(null);
          setError(
            err instanceof APIError ? err.message : "Couldn't grant access.",
          );
        },
      },
    );
  }

  if (members.isLoading) return <Skeleton className="h-32 w-full" />;

  return (
    <div className="space-y-3">
      {error && (
        <Alert variant="destructive">
          <AlertDescription role="alert">{error}</AlertDescription>
        </Alert>
      )}
      {candidates.length === 0 && (
        <EmptyState
          title="Nobody else to add"
          description="Every other org member already has access to this tenant, or your org doesn't have any other members yet."
        />
      )}
      {candidates.length > 0 && (
        <div className="max-h-80 space-y-2 overflow-y-auto">
          {candidates.map((m) => (
            <div
              key={m.email}
              className="flex items-center justify-between gap-2 rounded-[var(--radius)] border border-border p-2.5"
            >
              <div className="min-w-0">
                <div className="truncate text-sm font-medium">{m.email}</div>
                <div className="truncate text-xs text-text-muted">
                  {m.tenants.length > 0
                    ? `Already in: ${m.tenants
                        .map((t) => `${t.tenant_name}${t.role ? ` (${t.role})` : ""}`)
                        .join(", ")}`
                    : "No tenant access yet"}
                </div>
              </div>
              <div className="flex shrink-0 items-center gap-2">
                <Select
                  value={roleByEmail[m.email] ?? ""}
                  onValueChange={(v) =>
                    setRoleByEmail((prev) => ({ ...prev, [m.email]: v }))
                  }
                >
                  <SelectTrigger
                    aria-label={`Role for ${m.email}`}
                    size="sm"
                    className="w-36"
                  >
                    <SelectValue placeholder="Role" />
                  </SelectTrigger>
                  <SelectContent>
                    {ROLES.map((r) => (
                      <SelectItem key={r} value={r}>
                        {r}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
                <Button
                  size="sm"
                  disabled={busyEmail === m.email}
                  onClick={() => handleGrant(m.email)}
                >
                  {busyEmail === m.email ? "Adding…" : "Add"}
                </Button>
              </div>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}
