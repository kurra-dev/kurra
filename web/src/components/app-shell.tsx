import type { ReactNode } from "react";
import { Link } from "@tanstack/react-router";
import { useQueryClient } from "@tanstack/react-query";

import { useAuth, signOut } from "@/lib/auth";
import { Avatar, AvatarFallback } from "@/components/ui/avatar";
import { Button } from "@/components/ui/button";

// Real screens backed by an existing route — see the functional design §5.
const NAV_ITEMS = [
  { to: "/dashboard", label: "Dashboard" },
  { to: "/upstreams", label: "Upstreams" },
  { to: "/credentials", label: "Credentials" },
  { to: "/bucket", label: "Bucket" },
  { to: "/tokens", label: "Tokens" },
  { to: "/users", label: "Users" },
  { to: "/rbac", label: "RBAC" },
  { to: "/settings", label: "Settings" },
  { to: "/usage", label: "Usage & entitlements" },
] as const;

// No org switcher, no tenant switcher, no "Package Browser" item — see
// the frontend plan scope notes: both are
// marked "proposed, no backend" in the functional design itself. The
// topbar shows the org/tenant name as static text instead, matching the
// IA's own "skip switcher chrome" rule for a single-tenant user.
export function AppShell({ children }: { children: ReactNode }) {
  const { me } = useAuth();
  const queryClient = useQueryClient();
  const initials = (me.user_id || me.tenant.name).slice(0, 2).toUpperCase();

  return (
    <div className="flex min-h-screen bg-bg text-text">
      <aside className="flex w-[235px] shrink-0 flex-col border-r border-border-strong bg-surface py-5">
        <div className="mb-3 flex h-9 items-center gap-2 border-b border-border px-5 pb-5 font-mono text-base font-bold">
          <span className="flex h-[26px] w-[26px] items-center justify-center rounded-[7px] bg-primary text-primary-foreground">
            <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <path d="m21 16-9 5-9-5" />
              <path d="m3 7 9 5 9-5" />
              <path d="M12 22V12" />
              <path d="m21 7-9-5-9 5" />
            </svg>
          </span>
          kurra
        </div>
        <nav className="flex flex-col gap-1 px-2" aria-label="Main">
          {NAV_ITEMS.map((item) => (
            <Link
              key={item.to}
              to={item.to}
              className="rounded-[var(--radius)] border-l-[3px] border-transparent px-3 py-2 text-sm text-text-muted hover:bg-surface-alt hover:text-text"
              activeProps={{
                className:
                  "rounded-[var(--radius)] border-l-[3px] !border-accent bg-accent-soft px-3 py-2 text-sm font-semibold text-text",
              }}
            >
              {item.label}
            </Link>
          ))}
          {me.role === "admin" && (
            <Link
              to="/org"
              className="rounded-[var(--radius)] border-l-[3px] border-transparent px-3 py-2 text-sm text-text-muted hover:bg-surface-alt hover:text-text"
              activeProps={{
                className:
                  "rounded-[var(--radius)] border-l-[3px] !border-accent bg-accent-soft px-3 py-2 text-sm font-semibold text-text",
              }}
            >
              Org settings
            </Link>
          )}
        </nav>
        <div className="mx-4 mt-auto rounded-[var(--radius)] border border-border bg-surface-alt px-3 py-2.5 text-xs leading-relaxed text-text-muted">
          {me.organization.name}
          <br />
          <span className="font-semibold text-text">{me.tenant.name}</span> tenant
        </div>
      </aside>
      <div className="flex min-w-0 flex-1 flex-col">
        <header className="flex h-14 shrink-0 items-center justify-between border-b border-border-strong bg-surface px-6">
          <div className="flex items-center gap-1.5 text-sm text-text-muted">
            {me.organization.name} <span aria-hidden="true">/</span>{" "}
            <b className="font-semibold text-text">{me.tenant.name}</b>
          </div>
          <div className="flex items-center gap-3">
            <Avatar title={`${me.user_id || "you"} — ${me.role}`}>
              <AvatarFallback>{initials}</AvatarFallback>
            </Avatar>
            <Button variant="ghost" size="sm" onClick={() => signOut(queryClient)}>
              Sign out
            </Button>
          </div>
        </header>
        <main className="flex-1 overflow-auto px-8 py-7">{children}</main>
      </div>
    </div>
  );
}
