import { useState } from "react";
import { Check } from "lucide-react";

import { useAuth } from "@/lib/auth";
import { useMyOrganizations } from "@/lib/queries/org";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";

// Backed by GET /api/v1/organizations (member-scoped — every org the
// caller belongs to via any tenant membership). Listing is real; actually
// switching isn't yet — kurra's data model is one-user-one-tenant today
// (tenancy.User.TenantID is a fixed field, not a set — see tenancy.User's
// doc) and a session is minted for exactly one tenant at sign-in, so
// there's no "reissue my session for a different org" endpoint to call
// here. Only the current org is interactive (closes the dialog); every
// other one it lists is disabled with a note, same posture the old mock
// data took toward its fake example entries, now honest about real ones
// instead. Search filters the real list client-side.
export function SwitcherDialog({
  open,
  onOpenChange,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const { me } = useAuth();
  const organizations = useMyOrganizations();
  const [query, setQuery] = useState("");

  const filtered = (organizations.data ?? []).filter(
    (org) => query === "" || org.name.toLowerCase().includes(query.toLowerCase()),
  );

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent aria-label="Switch organization">
        <DialogHeader>
          <DialogTitle>Switch organization</DialogTitle>
        </DialogHeader>
        <Input
          placeholder="Search organizations…"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          aria-label="Search organizations"
        />
        <div className="mt-3 max-h-72 space-y-0.5 overflow-y-auto">
          {organizations.isLoading && <Skeleton className="h-9 w-full" />}
          {filtered.map((org) => {
            const current = org.id === me.organization.id;
            return (
              <button
                key={org.id}
                type="button"
                disabled={!current}
                onClick={() => onOpenChange(false)}
                className="flex w-full items-center gap-2 rounded-[var(--radius)] px-2.5 py-2 text-left text-sm text-text hover:bg-surface-alt disabled:cursor-default disabled:opacity-100 enabled:cursor-pointer"
              >
                <Check
                  className={`h-3.5 w-3.5 ${current ? "opacity-100 text-accent" : "opacity-0"}`}
                  aria-hidden="true"
                />
                {org.name}
                <span className="ml-auto text-xs text-text-muted">
                  {current ? me.tenant.name : "switching not available yet"}
                </span>
              </button>
            );
          })}
        </div>
      </DialogContent>
    </Dialog>
  );
}
