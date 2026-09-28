import { useEffect, useState, type ReactNode } from "react";
import { Link, useRouterState } from "@tanstack/react-router";
import { useQueryClient } from "@tanstack/react-query";
import {
  Archive,
  BookOpen,
  Building2,
  ChevronLeft,
  ChevronRight,
  Github,
  LogOut,
  Menu,
  Moon,
  Search,
  Settings,
  Shield,
  Sun,
  Users,
  X,
} from "lucide-react";

import { useAuth, signOut } from "@/lib/auth";
import { useTheme } from "@/lib/theme";
import { Avatar, AvatarImage, AvatarFallback } from "@/components/ui/avatar";
import { OrgSwitcher } from "@/components/org-switcher";
import { GlobalSearch } from "@/components/global-search";
import {
  DropdownMenu,
  DropdownMenuTrigger,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
} from "@/components/ui/dropdown-menu";

const SIDEBAR_STORAGE_KEY = "kurra-sidebar-collapsed";

function storedSidebarCollapsed(): boolean {
  try {
    return localStorage.getItem(SIDEBAR_STORAGE_KEY) === "1";
  } catch {
    return false;
  }
}

// The "Core Flows v3" wireframe's 5-section nav (Search / Registry /
// Access / Compliance / Organization) — see
// the wireframe migration tracker. Registry/Access/Compliance/
// Organization are now all real consolidated tabbed pages (see
// *-layout.tsx), so each is one flat nav link, matching the wireframe's
// own flat sidebar — the tabs live inside the page, not as an
// expandable sidebar list anymore (compliance-layout.tsx is the last of
// the four — Governance + Security advisories, its two previous
// expandable-group children, plus a new not-yet-real Policies tab).
// Compliance is the one flat link that's still conditionally rendered
// rather than always shown: both of its real tabs require
// governance:read, so — like the expandable group it replaced — the
// whole nav item disappears for a caller with neither, rather than
// linking somewhere that 403s. The old standalone Settings item below
// the divider has been retired — its only non-duplicate piece (the
// tenant settings JSON editor) moved to a per-row action on Organization
// -> Tenants (screens/tenants.tsx); tenant rename/delete were already
// fully superseded there. The old Dashboard item that used to sit
// alongside Settings has also been retired — its stat cards moved into
// Organization -> Usage, and Search is the landing page now.
const NAV_LINKS = [
  {
    to: "/registry/upstreams",
    activeMatch: "/registry",
    label: "Registry",
    icon: Archive,
  },
  {
    to: "/access/users",
    activeMatch: "/access",
    label: "Access",
    icon: Users,
  },
  {
    to: "/compliance/governance",
    activeMatch: "/compliance",
    label: "Compliance",
    icon: Shield,
    permission: "governance:read",
  },
] as const;

// Organization's own tabs are permission-gated (unlike Registry/
// Access), so its single nav link has to resolve to whichever tab the
// caller can actually use — the same checks organization-layout.tsx
// applies to its own tab bar. "Usage & entitlements" carries no
// permission at all, so this always resolves to something real.
const ORGANIZATION_TABS = [
  { to: "/organization/settings", permission: "org_memberships:write" },
  { to: "/organization/tenants", permission: "org_tenants:read" },
  { to: "/organization/usage" },
] as const;

const navLinkClass =
  "rounded-[var(--radius)] border-l-[3px] border-transparent px-3 py-2 text-sm text-text-muted hover:bg-surface-alt hover:text-text";
const navLinkActiveClass =
  "rounded-[var(--radius)] border-l-[3px] !border-accent bg-accent-soft px-3 py-2 text-sm font-semibold text-text";

// flatNavLink renders one top-level sidebar item with no children —
// Search, and now Registry/Access/Organization now that each is one
// consolidated tabbed page rather than an expandable list of routes.
// Factored out since all four need the identical collapsed/expanded
// treatment Search already had inline before Registry/Access/
// Organization needed the same shape.
//
// Computes its own active/inactive className from `pathname` against
// `activeMatch` (the section's own root, e.g. "/access" — not `to`,
// which is just wherever the link happens to navigate to, the first
// tab of a multi-tab section) rather than TanStack Router's own Link
// activeProps, for two reasons PageTabs' own doc comment already found
// the first of: activeProps merges onto the base className instead of
// replacing it, so Tailwind's generated stylesheet order rather than
// JSX source order decides which of the conflicting pair wins. Second,
// Link's own default (non-exact) active-match is plain string-prefix
// matching against `to` itself — fine for `to === activeMatch`, but
// wrong once `to` is one specific tab's path: every other tab of the
// same section then fails to highlight the section's nav item at all
// (confirmed live — tab 1 highlighted, tabs 2+ didn't).
function flatNavLink(
  to: string,
  activeMatch: string,
  label: string,
  Icon: typeof Search,
  isCollapsed: boolean,
  pathname: string,
  onClick: () => void,
) {
  const isActive =
    pathname === activeMatch || pathname.startsWith(`${activeMatch}/`);
  return (
    <Link
      key={to}
      to={to}
      onClick={onClick}
      title={isCollapsed ? label : undefined}
      className={
        isActive
          ? isCollapsed
            ? "flex w-9 items-center justify-center rounded-[var(--radius)] bg-accent-soft p-2 text-text"
            : navLinkActiveClass
          : isCollapsed
            ? "flex w-9 items-center justify-center rounded-[var(--radius)] p-2 text-text-muted hover:bg-surface-alt hover:text-text"
            : navLinkClass
      }
    >
      {isCollapsed ? (
        <Icon className="h-4 w-4" aria-hidden="true" />
      ) : (
        <span className="flex items-center gap-2.5">
          <Icon className="h-4 w-4 opacity-85" aria-hidden="true" />
          {label}
        </span>
      )}
    </Link>
  );
}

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
  const organizationHref =
    ORGANIZATION_TABS.find(
      (t) => !("permission" in t) || me.permissions.includes(t.permission),
    )?.to ?? "/organization/usage";
  const pathname = useRouterState({ select: (s) => s.location.pathname });
  const [navOpen, setNavOpen] = useState(false);
  const [collapsed, setCollapsed] = useState(storedSidebarCollapsed);
  // Below md, GlobalSearch has no room to sit inline next to the org
  // switcher and account menu — mobileSearchOpen swaps the whole header
  // row over to it instead, same "collapse to an icon, expand to a full
  // takeover" behavior GitHub's own header search uses.
  const [mobileSearchOpen, setMobileSearchOpen] = useState(false);

  function toggleCollapsed() {
    setCollapsed((prev) => {
      const next = !prev;
      try {
        localStorage.setItem(SIDEBAR_STORAGE_KEY, next ? "1" : "0");
      } catch {
        // ignore — collapse state still applies for this session
      }
      return next;
    });
  }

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

  // isCollapsed drives the desktop rail's expanded/icon-only rendering.
  // The mobile drawer always calls this with isCollapsed=false and
  // showCollapseToggle=false — collapsing to an icon-only rail is a
  // desktop-sidebar concept; the off-canvas drawer already overlays the
  // full width, and flipping the persisted desktop preference from
  // inside the mobile drawer would be a confusing action with no
  // visible effect in that same drawer.
  function renderNav(isCollapsed: boolean, showCollapseToggle: boolean) {
    return (
      <>
        <div
          className={
            isCollapsed
              ? "mb-3 flex h-9 items-center justify-center border-b border-border pb-5 font-mono text-base font-bold"
              : "mb-3 flex h-9 items-center gap-2 border-b border-border px-5 pb-5 font-mono text-base font-bold"
          }
        >
          <span className="flex h-[26px] w-[26px] shrink-0 items-center justify-center rounded-[7px] bg-primary text-primary-foreground">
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
          {!isCollapsed && "KURRA"}
        </div>
        <nav
          className={
            isCollapsed
              ? "flex flex-col gap-1 px-2 items-center"
              : "flex flex-col gap-1 px-2"
          }
          aria-label="Main"
        >
          {flatNavLink(
            "/packages",
            "/packages",
            "Search",
            Search,
            isCollapsed,
            pathname,
            () => setNavOpen(false),
          )}
          {NAV_LINKS.filter(
            (item) =>
              !("permission" in item) ||
              me.permissions.includes(item.permission),
          ).map((item) =>
            flatNavLink(
              item.to,
              item.activeMatch,
              item.label,
              item.icon,
              isCollapsed,
              pathname,
              () => setNavOpen(false),
            ),
          )}

          {flatNavLink(
            organizationHref,
            "/organization",
            "Organization",
            Building2,
            isCollapsed,
            pathname,
            () => setNavOpen(false),
          )}
        </nav>
        {/* Collapsed: the toggle keeps its own row above the icon stack —
            plenty of vertical room in a 56px-wide rail, and pairing it
            inline with two more icons there would crowd the column.
            Expanded: merged into the docs/GitHub row below instead of a
            separate right-aligned row of its own — three icon buttons,
            one row, one style (was the sidebar's own visible
            misalignment: the toggle sat alone above, plain hover style,
            while docs/GitHub got the bordered-box treatment). */}
        {showCollapseToggle && isCollapsed && (
          <div className="mx-2 mt-auto flex flex-col-reverse items-center gap-2.5 border-t border-border pt-3">
            <button
              type="button"
              onClick={toggleCollapsed}
              aria-label="Expand sidebar"
              title="Expand sidebar"
              className="flex h-6 w-6 shrink-0 items-center justify-center rounded-[var(--radius)] text-text-muted hover:bg-surface-alt hover:text-text"
            >
              <ChevronRight className="h-3.5 w-3.5" aria-hidden="true" />
            </button>
          </div>
        )}
        <div
          className={
            isCollapsed
              ? "mx-2 mt-2 flex flex-col items-center gap-2"
              : "mx-3 mt-auto flex items-center gap-2 border-t border-border pt-3"
          }
        >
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
          {showCollapseToggle && !isCollapsed && (
            <button
              type="button"
              onClick={toggleCollapsed}
              aria-label="Collapse sidebar"
              title="Collapse sidebar"
              className="ml-auto flex items-center justify-center rounded-[var(--radius)] border border-border bg-surface-alt p-2.5 text-text-muted hover:bg-surface hover:text-text"
            >
              <ChevronLeft className="h-4 w-4" aria-hidden="true" />
            </button>
          )}
        </div>
      </>
    );
  }

  return (
    <div className="flex h-screen overflow-hidden bg-bg text-text">
      {/* Desktop sidebar — static column, lg and up only. Width matches
          the wireframe's 180px expanded / 56px collapsed rail. */}
      <aside
        className={
          collapsed
            ? "hidden w-14 shrink-0 flex-col border-r border-border-strong bg-surface py-4 lg:flex"
            : "hidden w-[225px] shrink-0 flex-col border-r border-border-strong bg-surface py-5 lg:flex"
        }
      >
        {renderNav(collapsed, true)}
      </aside>

      {/* Mobile drawer — off-canvas below lg, backdrop closes it. Always
          renders expanded, regardless of the desktop collapse state. */}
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
            className="relative flex h-full w-[225px] flex-col border-r border-border-strong bg-surface py-5"
          >
            <button
              type="button"
              onClick={() => setNavOpen(false)}
              aria-label="Close navigation"
              className="absolute right-2 top-2 rounded-[var(--radius)] p-1.5 text-text-muted hover:bg-surface-alt hover:text-text"
            >
              <X className="h-4 w-4" />
            </button>
            {renderNav(false, false)}
          </aside>
        </div>
      )}

      <div className="flex min-w-0 flex-1 flex-col">
        <header className="flex h-14 shrink-0 items-center gap-2 border-b border-border-strong bg-surface px-4 sm:px-6">
          {!mobileSearchOpen && (
            <div className="flex min-w-0 shrink-0 items-center gap-1">
              <button
                type="button"
                onClick={() => setNavOpen(true)}
                aria-label="Open navigation"
                className="rounded-[var(--radius)] p-1.5 text-text-muted hover:bg-surface-alt hover:text-text lg:hidden"
              >
                <Menu className="h-5 w-5" />
              </button>
              <OrgSwitcher />
            </div>
          )}

          {/* The permanent, majority-of-the-header search box (GitHub's
              own top-nav search is the model) — always visible at md and
              up, between the org switcher and the account menu. Below
              md there's no room for it inline, so it only appears once
              mobileSearchOpen is toggled on, taking over the whole row. */}
          <div className="hidden min-w-0 flex-1 md:block">
            <GlobalSearch />
          </div>

          {mobileSearchOpen && (
            <div className="flex min-w-0 flex-1 items-center gap-1 md:hidden">
              <GlobalSearch autoFocus className="flex-1" />
              <button
                type="button"
                onClick={() => setMobileSearchOpen(false)}
                aria-label="Close search"
                className="rounded-[var(--radius)] p-1.5 text-text-muted hover:bg-surface-alt hover:text-text"
              >
                <X className="h-5 w-5" />
              </button>
            </div>
          )}

          {!mobileSearchOpen && (
            <div className="ml-auto flex shrink-0 items-center gap-1 md:hidden">
              <button
                type="button"
                onClick={() => setMobileSearchOpen(true)}
                aria-label="Search packages"
                className="rounded-[var(--radius)] p-1.5 text-text-muted hover:bg-surface-alt hover:text-text"
              >
                <Search className="h-5 w-5" />
              </button>
            </div>
          )}

          {!mobileSearchOpen && (
            <div className="flex shrink-0 items-center gap-3">
              <DropdownMenu>
                <DropdownMenuTrigger asChild>
                  <button
                    type="button"
                    aria-label="Account"
                    title="Account"
                    className="flex items-center gap-2 rounded-full py-1 pl-1 pr-2.5 text-sm text-text-muted hover:bg-surface-alt hover:text-text sm:pr-3"
                  >
                    <Avatar>
                      {me.avatar_url && (
                        <AvatarImage src={me.avatar_url} alt="" />
                      )}
                      <AvatarFallback>{initials}</AvatarFallback>
                    </Avatar>
                    <span className="hidden max-w-30 truncate font-medium sm:inline">
                      {me.name || me.login || "Account"}
                    </span>
                  </button>
                </DropdownMenuTrigger>
                <DropdownMenuContent>
                  <DropdownMenuLabel>
                    {me.name || me.login || "Account"}
                  </DropdownMenuLabel>
                  <DropdownMenuItem asChild>
                    <Link to="/account/general">
                      <Settings aria-hidden="true" />
                      Profile settings
                    </Link>
                  </DropdownMenuItem>
                  <DropdownMenuItem
                    onSelect={(e) => {
                      e.preventDefault();
                      toggleTheme();
                    }}
                  >
                    {theme === "dark" ? (
                      <Sun aria-hidden="true" />
                    ) : (
                      <Moon aria-hidden="true" />
                    )}
                    {theme === "dark"
                      ? "Switch to light mode"
                      : "Switch to dark mode"}
                  </DropdownMenuItem>
                  <DropdownMenuSeparator />
                  <DropdownMenuItem onSelect={() => signOut(queryClient)}>
                    <LogOut aria-hidden="true" />
                    Sign out
                  </DropdownMenuItem>
                </DropdownMenuContent>
              </DropdownMenu>
            </div>
          )}
        </header>
        <main className="flex-1 overflow-auto overscroll-contain px-4 py-6 sm:px-8 sm:py-7">
          {children}
        </main>
      </div>
    </div>
  );
}
