import { useEffect, useState, type ReactNode } from "react";
import { Link } from "@tanstack/react-router";
import { useQueryClient } from "@tanstack/react-query";
import {
  BookOpen,
  ChevronDown,
  Github,
  Menu,
  Moon,
  Sun,
  X,
} from "lucide-react";

import { useAuth, signOut } from "@/lib/auth";
import { useTheme } from "@/lib/theme";
import { Avatar, AvatarImage, AvatarFallback } from "@/components/ui/avatar";
import { Button } from "@/components/ui/button";
import { SwitcherDialog } from "@/components/switcher-dialog";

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

const navLinkClass =
  "rounded-[var(--radius)] border-l-[3px] border-transparent px-3 py-2 text-sm text-text-muted hover:bg-surface-alt hover:text-text";
const navLinkActiveClass =
  "rounded-[var(--radius)] border-l-[3px] !border-accent bg-accent-soft px-3 py-2 text-sm font-semibold text-text";

// No org switcher, no tenant switcher — see docs/design/
// the frontend plan scope notes: both are marked
// "proposed, no backend" in the functional design itself, and the
// switcher dialog below is still a preview, not wired to a real
// list-orgs route that doesn't exist. The topbar still shows the org/
// tenant name as static/clickable text rather than a functioning
// cross-tenant switch, matching the IA's "skip switcher chrome" rule for
// a single-tenant user. Package browser (below) is no longer part of
// that list — it's backed by a real search/detail API now.
//
// Below the `lg` breakpoint the sidebar becomes an off-canvas drawer
// (hamburger-triggered) instead of a fixed column — see
// the functional design §4's responsive principle.
export function AppShell({ children }: { children: ReactNode }) {
  const { me } = useAuth();
  const { theme, toggleTheme } = useTheme();
  const queryClient = useQueryClient();
  // user_id is a UUID, never a meaningful display source — prefer the
  // resolved display name/login (see api.Deps.Profile), falling back to
  // the tenant name only when neither is on file (e.g. a machine token).
  const initials = (me.name || me.login || me.tenant.name)
    .slice(0, 2)
    .toUpperCase();
  const [switcherOpen, setSwitcherOpen] = useState(false);
  const [navOpen, setNavOpen] = useState(false);

  // Escape closes the drawer; keeps it in sync if the viewport crosses
  // the lg breakpoint while open.
  useEffect(() => {
    if (!navOpen) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") setNavOpen(false);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [navOpen]);

  const nav = (
    <>
      <div className="mb-3 flex h-9 items-center gap-2 border-b border-border px-5 pb-5 font-mono text-base font-bold">
        <span className="flex h-[26px] w-[26px] items-center justify-center rounded-[7px] bg-primary text-primary-foreground">
          <svg
            width="14"
            height="14"
            viewBox="0 0 24 24"
            fill="none"
            stroke="currentColor"
            strokeWidth="2.2"
            strokeLinecap="round"
            strokeLinejoin="round"
            aria-hidden="true"
          >
            <path d="m21 16-9 5-9-5" />
            <path d="m3 7 9 5 9-5" />
            <path d="M12 22V12" />
            <path d="m21 7-9-5-9 5" />
          </svg>
        </span>
        KURRA
      </div>
      <nav className="flex flex-col gap-1 px-2" aria-label="Main">
        {NAV_ITEMS.map((item) => (
          <Link
            key={item.to}
            to={item.to}
            onClick={() => setNavOpen(false)}
            className={navLinkClass}
            activeProps={{ className: navLinkActiveClass }}
          >
            {item.label}
          </Link>
        ))}
        {/* Gated on the real resolved permission (me.permissions, from
            GET /me), not the display-only role name — a tenant's own
            custom role shows this exactly when its bundle actually
            grants governance:read, the same way the server enforces
            reading the Governance queue, rather than only ever matching
            "admin"/"security_manager" by name. Among the five system
            roles this is unchanged from before except one real fix:
            auditor (which also has governance:read, decision 14) now
            correctly sees this link too — the old role-name check
            excluded it, even though the GET routes it needs never did. */}
        {me.permissions.includes("governance:read") && (
          <Link
            to="/governance"
            onClick={() => setNavOpen(false)}
            className={navLinkClass}
            activeProps={{ className: navLinkActiveClass }}
          >
            Governance
          </Link>
        )}
        {/* Same governance:read gate as Governance above — same "why is
            this artifact flagged" admin persona, and the backing route
            (GET .../security/advisories) uses the same permission. */}
        {me.permissions.includes("governance:read") && (
          <Link
            to="/security"
            onClick={() => setNavOpen(false)}
            className={navLinkClass}
            activeProps={{ className: navLinkActiveClass }}
          >
            Security advisories
          </Link>
        )}
        {/* org_memberships:write is the org-level permission only
            "admin" carries among the five system roles today — same
            visibility as the old me.role === "admin" check for every
            existing deployment, but a custom role that bundles it (or a
            future system role that does) now correctly sees this link
            too. This is a UX convenience only, like every check in this
            component — the real gate is server-side. */}
        {me.permissions.includes("org_memberships:write") && (
          <Link
            to="/org"
            onClick={() => setNavOpen(false)}
            className={navLinkClass}
            activeProps={{ className: navLinkActiveClass }}
          >
            Org settings
          </Link>
        )}
        {/* org_tenants:read — every system role that can see this
            organization's own tenant collection (today, just admin; see
            the org_tenants:read migration). Real gate is server-side,
            same posture as every other link here. */}
        {me.permissions.includes("org_tenants:read") && (
          <Link
            to="/tenants"
            onClick={() => setNavOpen(false)}
            className={navLinkClass}
            activeProps={{ className: navLinkActiveClass }}
          >
            Tenants
          </Link>
        )}
        <Link
          to="/packages"
          onClick={() => setNavOpen(false)}
          className={navLinkClass}
          activeProps={{ className: navLinkActiveClass }}
        >
          Package browser
        </Link>
      </nav>
      <div className="mx-4 mt-auto flex items-center gap-2">
        <button
          type="button"
          onClick={toggleTheme}
          aria-label={
            theme === "dark" ? "Switch to light mode" : "Switch to dark mode"
          }
          title={
            theme === "dark" ? "Switch to light mode" : "Switch to dark mode"
          }
          className="flex items-center justify-center rounded-[var(--radius)] border border-border bg-surface-alt p-2.5 text-text-muted hover:bg-surface hover:text-text"
        >
          {theme === "dark" ? (
            <Sun className="h-4 w-4" aria-hidden="true" />
          ) : (
            <Moon className="h-4 w-4" aria-hidden="true" />
          )}
        </button>
        <a
          href="/docs"
          target="_blank"
          rel="noopener noreferrer"
          aria-label="API docs"
          title="API docs"
          className="flex items-center justify-center rounded-[var(--radius)] border border-border bg-surface-alt p-2.5 text-text-muted hover:bg-surface hover:text-text"
        >
          <BookOpen className="h-4 w-4" aria-hidden="true" />
        </a>
        <a
          href="https://github.com/kurra-dev/kurra"
          target="_blank"
          rel="noopener noreferrer"
          aria-label="Kurra on GitHub"
          title="Kurra on GitHub"
          className="flex items-center justify-center rounded-[var(--radius)] border border-border bg-surface-alt p-2.5 text-text-muted hover:bg-surface hover:text-text"
        >
          <Github className="h-4 w-4" aria-hidden="true" />
        </a>
      </div>
    </>
  );

  return (
    <div className="flex min-h-screen bg-bg text-text">
      {/* Desktop sidebar — static column, lg and up only. */}
      <aside className="hidden w-[235px] shrink-0 flex-col border-r border-border-strong bg-surface py-5 lg:flex">
        {nav}
      </aside>

      {/* Mobile drawer — off-canvas below lg, backdrop closes it. */}
      {navOpen && (
        <div className="fixed inset-0 z-40 lg:hidden">
          <div
            className="absolute inset-0 bg-black/50"
            onClick={() => setNavOpen(false)}
            aria-hidden="true"
          />
          <aside
            role="dialog"
            aria-label="Main navigation"
            className="relative flex h-full w-[235px] flex-col border-r border-border-strong bg-surface py-5"
          >
            <button
              type="button"
              onClick={() => setNavOpen(false)}
              aria-label="Close navigation"
              className="absolute right-2 top-2 rounded-[var(--radius)] p-1.5 text-text-muted hover:bg-surface-alt hover:text-text"
            >
              <X className="h-4 w-4" />
            </button>
            {nav}
          </aside>
        </div>
      )}

      <div className="flex min-w-0 flex-1 flex-col">
        <header className="flex h-14 shrink-0 items-center justify-between gap-2 border-b border-border-strong bg-surface px-4 sm:px-6">
          <div className="flex min-w-0 items-center gap-1">
            <button
              type="button"
              onClick={() => setNavOpen(true)}
              aria-label="Open navigation"
              className="rounded-[var(--radius)] p-1.5 text-text-muted hover:bg-surface-alt hover:text-text lg:hidden"
            >
              <Menu className="h-5 w-5" />
            </button>
            <button
              type="button"
              onClick={() => setSwitcherOpen(true)}
              className="flex min-w-0 items-center gap-1.5 truncate rounded-[var(--radius)] px-2 py-1 text-sm text-text-muted hover:bg-surface-alt"
            >
              <span className="truncate">{me.organization.name}</span>{" "}
              <span aria-hidden="true">/</span>{" "}
              <b className="truncate font-semibold text-text">
                {me.tenant.name}
              </b>
              <ChevronDown
                className="h-3.5 w-3.5 shrink-0"
                aria-hidden="true"
              />
            </button>
          </div>
          <SwitcherDialog open={switcherOpen} onOpenChange={setSwitcherOpen} />
          <div className="flex shrink-0 items-center gap-3">
            <Avatar title={`${me.name || me.login || me.user_id} — ${me.role}`}>
              {me.avatar_url && <AvatarImage src={me.avatar_url} alt="" />}
              <AvatarFallback>{initials}</AvatarFallback>
            </Avatar>
            <Button
              variant="ghost"
              size="sm"
              onClick={() => signOut(queryClient)}
              className="hidden sm:inline-flex"
            >
              Sign out
            </Button>
          </div>
        </header>
        <main className="flex-1 overflow-auto px-4 py-6 sm:px-8 sm:py-7">
          {children}
        </main>
      </div>
    </div>
  );
}
