import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { useLocation } from "@tanstack/react-router";
import { useQueryClient } from "@tanstack/react-query";

import { KeyboardShortcutSheet } from "@/components/keyboard-shortcut-sheet";
import {
  readStoredMenuState,
  SECTION_ORDER,
  Shell,
  type ShellSectionId,
  type ShellAccountData,
  type ShellRenderLink,
  type ShellScopeChange,
} from "@/components/shell";
import { useToast } from "@/components/toast";

import { signOut, useAuth } from "../lib/auth";
import {
  shellApi,
  shellKeys,
  useEntitlements,
  useMyOrganizations,
  useMyTenantsInOrg,
  useShellCounts,
} from "../lib/queries/shell";
import { APP_BASE } from "../lib/paths";
import { AppLink } from "./links";
import { useNavigateToHref } from "./navigate";
import {
  NAV_ITEMS,
  OLD_APP_BASE,
  buildSections,
  currentNavId,
  hrefFor,
  isLocked,
  lockedReason,
  searchHref,
  type NavAccess,
} from "./nav";
import { routeSearchKey } from "./search-focus";
import { AppCommandPalette } from "./palette";
import { buildScope, landingAfterSwitch, pickTenantForOrg } from "./scope";
import { useTheme } from "./theme";

const DOCS_HREF = "/docs";
const TENANTS_HREF = hrefFor(
  NAV_ITEMS.find((i) => i.id === "organization.tenants") ?? {
    path: "/organization/tenants",
    implemented: false,
  },
);
const BILLING_HREF = `${OLD_APP_BASE}/billing`;
// This app's own Account page (a router link); the old console keeps /account/general.
const PROFILE_HREF = `${APP_BASE}/account`;

// The kurra mark: the specimen's brand square with a mono "k". Links home (Search).
function Logo() {
  return (
    <AppLink
      href={searchHref}
      aria-label="kurra home"
      className="grid size-7 flex-none place-items-center rounded-control bg-brand text-on-brand no-underline [font:600_14px/1_var(--font-mono)]"
    >
      k
    </AppLink>
  );
}

const PERSIST_KEY = "app";
const FULL_MENU = "(min-width: 1280px)";
const DRAWER = "(max-width: 767.98px)";

function useMediaQuery(query: string): boolean {
  const [matches, setMatches] = useState(() =>
    typeof window.matchMedia === "function"
      ? window.matchMedia(query).matches
      : false,
  );
  useEffect(() => {
    if (typeof window.matchMedia !== "function") return;
    const list = window.matchMedia(query);
    const on = () => setMatches(list.matches);
    on();
    list.addEventListener("change", on);
    return () => list.removeEventListener("change", on);
  }, [query]);
  return matches;
}

/**
 * Tracks what the menu shows so only visible counts are requested: a count is on screen only in the full
 * menu (not collapsed to the rail) or an open drawer, and only under an expanded section.
 */
function useMenuVisibility() {
  const [expanded, setExpanded] = useState<readonly ShellSectionId[]>(
    () => readStoredMenuState(PERSIST_KEY).expanded ?? SECTION_ORDER,
  );
  const [collapsed, setCollapsed] = useState<boolean>(
    () => readStoredMenuState(PERSIST_KEY).collapsed ?? false,
  );
  const [drawerOpen, setDrawerOpen] = useState(false);
  const full = useMediaQuery(FULL_MENU);
  const drawer = useMediaQuery(DRAWER);
  const countsShown = drawer ? drawerOpen : full && !collapsed;
  const visibility = useMemo(
    () => ({
      sections: countsShown ? expanded : [],
      // The rail dot and a collapsed heading show it; only a closed drawer hides everything.
      attention: drawer ? drawerOpen : true,
    }),
    [countsShown, expanded, drawer, drawerOpen],
  );
  return {
    visibility,
    expanded,
    setExpanded,
    collapsed,
    setCollapsed,
    drawerOpen,
    setDrawerOpen,
  };
}

/** The application frame for every authenticated screen: the design-system shell wired to the real API. */
export function AppLayout({ children }: { children: ReactNode }) {
  const { me } = useAuth();
  const queryClient = useQueryClient();
  const toast = useToast();
  const navigateToHref = useNavigateToHref();
  const pathname = useLocation({ select: (l) => l.pathname });
  const { theme, toggleTheme } = useTheme();
  const [paletteOpen, setPaletteOpen] = useState(false);

  const organizations = useMyOrganizations();
  const tenants = useMyTenantsInOrg(me.organization.id);
  const entitlements = useEntitlements(me.organization.id);

  const access = useMemo<NavAccess>(
    () => ({ permissions: me.permissions, entitlements: entitlements.data }),
    [me.permissions, entitlements.data],
  );
  const menu = useMenuVisibility();
  const counts = useShellCounts(
    { tenantId: me.tenant.id, orgId: me.organization.id },
    access,
    menu.visibility,
  );
  const sections = useMemo(
    () => buildSections(access, counts),
    [access, counts],
  );
  const current = currentNavId(pathname);
  const navigate = useCallback(
    (href: string) => routeSearchKey(href, current, navigateToHref),
    [current, navigateToHref],
  );

  const scope = useMemo(
    () =>
      buildScope(
        me,
        organizations.data,
        tenants.data,
        me.permissions.includes("org_tenants:read") ? TENANTS_HREF : undefined,
      ),
    [me, organizations.data, tenants.data],
  );

  // Licence-locked items keep their link (the page shows its own locked view) and draw the lock (G-52).
  const locked = useMemo(
    () =>
      new Map(
        NAV_ITEMS.filter((i) => isLocked(i, access)).map((i) => [
          hrefFor(i),
          { label: i.label, reason: lockedReason(i) ?? "Locked." },
        ]),
      ),
    [access],
  );
  const renderLink = useCallback<ShellRenderLink>(
    (props) => <AppLink {...props} locked={locked.get(props.href)} />,
    [locked],
  );

  const switching = useRef(false);
  const onScopeChange = useCallback(
    async ({ organizationId, tenantId }: ShellScopeChange) => {
      if (switching.current) return;
      if (organizationId === me.organization.id && tenantId === me.tenant.id) {
        return;
      }
      switching.current = true;
      try {
        let target = tenantId;
        if (organizationId !== me.organization.id) {
          const mine = await queryClient.fetchQuery({
            queryKey: shellKeys.myTenants(organizationId),
            queryFn: () => shellApi.myTenants(organizationId),
          });
          const next = pickTenantForOrg(mine, me.tenant.slug);
          if (!next) {
            toast.error("You have no tenant in that organization.");
            switching.current = false;
            return;
          }
          target = next.id;
        }
        await shellApi.switchTenant(target);
        // Every cached query is tenant scoped: leave with a full navigation (as web/ does), to the same
        // page when the new scope still has it, else the section's first sub-link (SHL-16).
        const fresh = await shellApi.me();
        window.location.assign(
          landingAfterSwitch({
            permissions: fresh.permissions,
            currentId: current,
            currentUrl: window.location.href,
            searchUrl: searchHref,
          }),
        );
      } catch (error) {
        switching.current = false;
        toast.error(
          error instanceof Error && error.message
            ? error.message
            : "Could not switch tenant.",
        );
      }
    },
    [me, current, queryClient, toast],
  );

  const account = useMemo<ShellAccountData>(
    () => ({
      name: me.name || me.login || me.tenant.name,
      imageSrc: me.avatar_url,
      items: [
        {
          id: "profile",
          label: "Profile settings",
          icon: "settings",
          href: PROFILE_HREF,
        },
        {
          id: "billing",
          label: "Billing",
          icon: "billing",
          href: BILLING_HREF,
        },
        {
          id: "create-organization",
          label: "Create organization",
          icon: "plus",
          onSelect: () => {
            // As web/'s switcher: mint an onboarding token, then the old app's onboarding page.
            shellApi.createOrganizationToken().then(
              ({ onboarding_token }) =>
                window.location.assign(
                  `${OLD_APP_BASE}/onboarding?token=${encodeURIComponent(onboarding_token)}`,
                ),
              (error: unknown) =>
                toast.error(
                  error instanceof Error && error.message
                    ? error.message
                    : "Could not start creating an organization.",
                ),
            );
          },
        },
        {
          id: "theme",
          label:
            theme === "dark" ? "Switch to light mode" : "Switch to dark mode",
          icon: theme === "dark" ? "sun" : "moon",
          onSelect: toggleTheme,
        },
        {
          id: "sign-out",
          label: "Sign out",
          icon: "sign-out",
          separatorBefore: true,
          onSelect: () => void signOut(queryClient),
        },
      ],
    }),
    [me, theme, toggleTheme, queryClient, toast],
  );

  return (
    <>
      <Shell
        sections={sections}
        searchHref={searchHref}
        docsHref={DOCS_HREF}
        logo={<Logo />}
        scope={scope}
        account={account}
        current={current}
        persistKey={PERSIST_KEY}
        open={menu.drawerOpen}
        onOpenChange={menu.setDrawerOpen}
        expanded={menu.expanded}
        onExpandedChange={menu.setExpanded}
        collapsed={menu.collapsed}
        onCollapsedChange={menu.setCollapsed}
        renderLink={renderLink}
        onNavigate={navigate}
        onOpenCommandPalette={() => setPaletteOpen(true)}
        onScopeChange={onScopeChange}
      >
        {children}
      </Shell>
      <AppCommandPalette
        open={paletteOpen}
        onOpenChange={setPaletteOpen}
        access={access}
        tenantName={me.tenant.name}
      />
      <KeyboardShortcutSheet />
    </>
  );
}
