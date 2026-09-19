import { useEffect, useState, type ReactNode } from "react";
import { Link } from "@tanstack/react-router";
import { useQueryClient } from "@tanstack/react-query";
import {
  Archive,
  BookOpen,
  Building2,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  Github,
  LayoutDashboard,
  Menu,
  Moon,
  Search,
  Settings as SettingsIcon,
  Shield,
  Sun,
  Users,
  X,
} from "lucide-react";

import { useAuth, signOut } from "@/lib/auth";
import { useTheme } from "@/lib/theme";
import { Avatar, AvatarImage, AvatarFallback } from "@/components/ui/avatar";
import { Button } from "@/components/ui/button";
import { SwitcherDialog } from "@/components/switcher-dialog";

const SIDEBAR_STORAGE_KEY = "kurra-sidebar-collapsed";

function storedSidebarCollapsed(): boolean {
  try {
    return localStorage.getItem(SIDEBAR_STORAGE_KEY) === "1";
  } catch {
    return false;
  }
}

// Interim grouping toward the "Core Flows v3" wireframe's 5-section nav
// (Search / Registry / Access / Compliance / Organization) — see
// the wireframe migration tracker. This is a visual reskin only:
// each group still links straight to today's real, separate routes
// rather than one consolidated tabbed page, since those consolidated
// pages (a Registry page with Upstreams/Credentials/Bucket tabs, an
// Access page with Users/Tokens/RBAC tabs, etc.) haven't been built
// yet — that's tracked as its own migration step per group. Dashboard
// and Settings don't fit any of the 5 groups: Dashboard is slated for
// retirement (its stat cards move into Organization -> Usage) and
// Settings has no wireframe at all yet, so both stay as their own
// standalone items until that lands.
const NAV_GROUPS = [
  {
    label: "Registry",
    icon: Archive,
    children: [
      { to: "/upstreams", label: "Upstreams" },
      { to: "/credentials", label: "Credentials" },
      { to: "/bucket", label: "Bucket" },
    ],
  },
  {
    label: "Access",
    icon: Users,
    children: [
      { to: "/users", label: "Users" },
      { to: "/tokens", label: "Tokens" },
      { to: "/rbac", label: "RBAC" },
    ],
  },
  {
    label: "Compliance",
    icon: Shield,
    children: [
      { to: "/governance", label: "Governance", permission: "governance:read" },
      {
        to: "/security",
        label: "Security advisories",
        permission: "governance:read",
      },
    ],
  },
  {
    label: "Organization",
    icon: Building2,
    children: [
      { to: "/org", label: "Org settings", permission: "org_memberships:write" },
      { to: "/tenants", label: "Tenants", permission: "org_tenants:read" },
      { to: "/usage", label: "Usage & entitlements" },
    ],
  },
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
  const [collapsed, setCollapsed] = useState(storedSidebarCollapsed);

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
          className={isCollapsed ? "flex flex-col gap-1 px-2 items-center" : "flex flex-col gap-1 px-2"}
          aria-label="Main"
        >
          <Link
            to="/packages"
            onClick={() => setNavOpen(false)}
            title={isCollapsed ? "Search" : undefined}
            className={isCollapsed ? "flex w-9 items-center justify-center rounded-[var(--radius)] p-2 text-text-muted hover:bg-surface-alt hover:text-text" : navLinkClass}
            activeProps={{
              className: isCollapsed
                ? "flex w-9 items-center justify-center rounded-[var(--radius)] bg-accent-soft p-2 text-text"
                : navLinkActiveClass,
            }}
          >
            {isCollapsed ? (
              <Search className="h-4 w-4" aria-hidden="true" />
            ) : (
              <span className="flex items-center gap-2.5">
                <Search className="h-4 w-4 opacity-85" aria-hidden="true" />
                Search
              </span>
            )}
          </Link>

          {NAV_GROUPS.map((group) => {
            const visibleChildren = group.children.filter(
              (c) => !("permission" in c) || me.permissions.includes(c.permission),
            );
            if (visibleChildren.length === 0) return null;
            const Icon = group.icon;
            if (isCollapsed) {
              const first = visibleChildren[0]!;
              return (
                <Link
                  key={group.label}
                  to={first.to}
                  onClick={() => setNavOpen(false)}
                  title={group.label}
                  className="flex w-9 items-center justify-center rounded-[var(--radius)] p-2 text-text-muted hover:bg-surface-alt hover:text-text"
                  activeProps={{
                    className:
                      "flex w-9 items-center justify-center rounded-[var(--radius)] bg-accent-soft p-2 text-text",
                  }}
                >
                  <Icon className="h-4 w-4" aria-hidden="true" />
                </Link>
              );
            }
            return (
              <div key={group.label} className="mt-2 first:mt-0">
                <div className="flex items-center gap-2 px-3 py-1 text-[11px] font-semibold uppercase tracking-wide text-text-muted">
                  <Icon className="h-3.5 w-3.5 opacity-85" aria-hidden="true" />
                  {group.label}
                </div>
                <div className="flex flex-col gap-1">
                  {visibleChildren.map((child) => (
                    <Link
                      key={child.to}
                      to={child.to}
                      onClick={() => setNavOpen(false)}
                      className={navLinkClass}
                      activeProps={{ className: navLinkActiveClass }}
                    >
                      {child.label}
                    </Link>
                  ))}
                </div>
              </div>
            );
          })}

          <div className="mt-2 border-t border-border pt-2">
            <Link
              to="/dashboard"
              onClick={() => setNavOpen(false)}
              title={isCollapsed ? "Dashboard" : undefined}
              className={
                isCollapsed
                  ? "flex w-9 items-center justify-center rounded-[var(--radius)] p-2 text-text-muted hover:bg-surface-alt hover:text-text"
                  : navLinkClass
              }
              activeProps={{
                className: isCollapsed
                  ? "flex w-9 items-center justify-center rounded-[var(--radius)] bg-accent-soft p-2 text-text"
                  : navLinkActiveClass,
              }}
            >
              {isCollapsed ? (
                <LayoutDashboard className="h-4 w-4" aria-hidden="true" />
              ) : (
                <span className="flex items-center gap-2.5">
                  <LayoutDashboard className="h-4 w-4 opacity-85" aria-hidden="true" />
                  Dashboard
                </span>
              )}
            </Link>
            <Link
              to="/settings"
              onClick={() => setNavOpen(false)}
              title={isCollapsed ? "Settings" : undefined}
              className={
                isCollapsed
                  ? "flex w-9 items-center justify-center rounded-[var(--radius)] p-2 text-text-muted hover:bg-surface-alt hover:text-text"
                  : navLinkClass
              }
              activeProps={{
                className: isCollapsed
                  ? "flex w-9 items-center justify-center rounded-[var(--radius)] bg-accent-soft p-2 text-text"
                  : navLinkActiveClass,
              }}
            >
              {isCollapsed ? (
                <SettingsIcon className="h-4 w-4" aria-hidden="true" />
              ) : (
                <span className="flex items-center gap-2.5">
                  <SettingsIcon className="h-4 w-4 opacity-85" aria-hidden="true" />
                  Settings
                </span>
              )}
            </Link>
          </div>
        </nav>
        <div
          className={
            isCollapsed
              ? "mx-2 mt-auto flex flex-col-reverse items-center gap-2.5 border-t border-border pt-3"
              : "mx-3 mt-auto flex items-center justify-between gap-2 border-t border-border pt-3"
          }
        >
          {!isCollapsed && (
            <span className="rounded-full border border-border px-2 py-0.5 text-[10px] text-text-muted">
              {me.role}
            </span>
          )}
          {showCollapseToggle && (
            <button
              type="button"
              onClick={toggleCollapsed}
              aria-label={isCollapsed ? "Expand sidebar" : "Collapse sidebar"}
              title={isCollapsed ? "Expand sidebar" : "Collapse sidebar"}
              className="flex h-6 w-6 shrink-0 items-center justify-center rounded-[var(--radius)] text-text-muted hover:bg-surface-alt hover:text-text"
            >
              {isCollapsed ? (
                <ChevronRight className="h-3.5 w-3.5" aria-hidden="true" />
              ) : (
                <ChevronLeft className="h-3.5 w-3.5" aria-hidden="true" />
              )}
            </button>
          )}
        </div>
        <div
          className={
            isCollapsed
              ? "mx-2 mt-2 flex flex-col items-center gap-2"
              : "mx-3 mt-2 flex items-center gap-2"
          }
        >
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
  }

  return (
    <div className="flex min-h-screen bg-bg text-text">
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
