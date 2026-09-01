import { useState } from "react";
import { Check } from "lucide-react";

import { useAuth } from "@/lib/auth";
import { ProposedBanner } from "@/components/proposed-banner";
import { Input } from "@/components/ui/input";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";

// Mock — no "list orgs/tenants for the current user" route exists (see
// the functional design §6 gap #1), and the switcher is also ahead of
// the one-user-one-tenant data model (§7 / the session auth design §2): nothing
// here beyond the signed-in user's own real org/tenant is real data.
// Search filters the mock list client-side so the interaction reads
// true even though the data behind it doesn't exist yet.
export function SwitcherDialog({
  open,
  onOpenChange,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const { me } = useAuth();
  const [query, setQuery] = useState("");

  const mockOrgs = [
    {
      name: me.organization.name,
      tenants: [{ id: me.tenant.id, name: me.tenant.name, current: true }],
    },
    {
      name: "Beta Industries (example)",
      tenants: [{ id: "mock-1", name: "Default", current: false }],
    },
  ];

  const filtered = mockOrgs
    .map((org) => ({
      ...org,
      tenants: org.tenants.filter(
        (t) =>
          query === "" ||
          org.name.toLowerCase().includes(query.toLowerCase()) ||
          t.name.toLowerCase().includes(query.toLowerCase()),
      ),
    }))
    .filter((org) => org.tenants.length > 0);

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent aria-label="Switch organization or tenant">
        <DialogHeader>
          <DialogTitle>Switch organization or tenant</DialogTitle>
        </DialogHeader>
        <ProposedBanner>
          Populating this list needs a &quot;list orgs/tenants for the current
          user&quot; route that doesn&apos;t exist yet — only your current
          org/tenant below is real.
        </ProposedBanner>
        <Input
          placeholder="Search orgs or tenants…"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          aria-label="Search orgs or tenants"
        />
        <div className="mt-3 max-h-72 space-y-4 overflow-y-auto">
          {filtered.map((org) => (
            <div key={org.name}>
              <div className="mb-1 text-xs font-semibold uppercase tracking-wide text-text-muted">
                {org.name}
              </div>
              <div className="flex flex-col gap-0.5">
                {org.tenants.map((t) => (
                  <button
                    key={t.id}
                    type="button"
                    disabled={!t.current}
                    onClick={() => onOpenChange(false)}
                    className="flex items-center gap-2 rounded-[var(--radius)] px-2.5 py-2 text-left text-sm text-text hover:bg-surface-alt disabled:cursor-default disabled:opacity-100 enabled:cursor-pointer"
                  >
                    <Check
                      className={`h-3.5 w-3.5 ${t.current ? "opacity-100 text-accent" : "opacity-0"}`}
                      aria-hidden="true"
                    />
                    {t.name}
                    {!t.current && (
                      <span className="ml-auto text-xs text-text-muted">
                        (example)
                      </span>
                    )}
                  </button>
                ))}
              </div>
            </div>
          ))}
        </div>
      </DialogContent>
    </Dialog>
  );
}
