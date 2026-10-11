import {
  Suspense,
  lazy,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { useLocation } from "@tanstack/react-router";
import { useQueryClient } from "@tanstack/react-query";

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
import { useLocale } from "@/lib/i18n";

import { ShellChromeProvider } from "../screens/error-pages/chrome";
import { UnavailablePage } from "../screens/error-pages/pages";
import { isOutage } from "../lib/api";
import { useApiErrorCopy } from "../lib/api-error-copy";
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
import { useMyInvites } from "../lib/queries/invites";
import { AppLink } from "./links";
import { useNavigateToHref } from "./navigate";
import {
  NAV_ITEMS,
  buildSections,
  currentNavId,
  hrefFor,
  isLocked,
  labelOf,
  linkForId,
  lockedReason,
  searchHref,
  type NavAccess,
} from "./nav";
import { useLayoutMessages } from "./layout.messages";
import { routeSearchKey } from "./search-focus";
import { buildScope, landingAfterSwitch, pickTenantForOrg } from "./scope";
import { useTheme } from "./theme";
import { useAfterIdle } from "./use-after-idle";

// The palette and the shortcut sheet are closed when the page appears, so their code loads once the page has settled
// rather than with it. Each answers its own key, so each is mounted soon after the page appears.
const AppCommandPalette = lazy(() =>
  import("./palette").then((m) => ({ default: m.AppCommandPalette })),
);
const KeyboardShortcutSheet = lazy(() =>
  import("@/components/keyboard-shortcut-sheet/keyboard-shortcut-sheet").then(
    (m) => ({ default: m.KeyboardShortcutSheet }),
  ),
);

const DOCS_HREF = "/docs";
// The scope switcher's "manage tenants" link (shown only with org_tenants:read, which the Tenants page needs).
const TENANTS_HREF = linkForId("organization.tenants");
// This app's own Account page (a router link).
const PROFILE_HREF = `${APP_BASE}/account`;

// The kurra mark: the specimen's brand square with a mono "k". Links home (Search).
function Logo() {
  const m = useLayoutMessages();
  return (
    <AppLink
      href={searchHref}
      aria-label={m.logoLabel}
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
    }),
    [countsShown, expanded],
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
  // A signal in the account menu only: a failed or empty list shows nothing.
  const inviteCount = useMyInvites().data?.length ?? 0;
  const toast = useToast();
  const m = useLayoutMessages();
  const errorCopy = useApiErrorCopy();
  const { locale } = useLocale();
  const navigateToHref = useNavigateToHref();
  const pathname = useLocation({ select: (l) => l.pathname });
  const { theme, toggleTheme } = useTheme();
  const [paletteOpen, setPaletteOpen] = useState(false);
  const settled = useAfterIdle();

  const organizations = useMyOrganizations();
  const tenants = useMyTenantsInOrg(me.organization.id);
  const entitlements = useEntitlements(me.organization.id);

  // A plan the caller can't read (no organization role) is null: nothing is marked locked.
  const access = useMemo<NavAccess>(
    () => ({
      permissions: me.permissions,
      entitlements: entitlements.data ?? undefined,
    }),
    [me.permissions, entitlements.data],
  );
  const menu = useMenuVisibility();
  const counts = useShellCounts(
    { tenantId: me.tenant.id, orgId: me.organization.id },
    access,
    menu.visibility,
  );
  // Labels resolve against the active locale when built, so a locale change must rebuild them.
  const sections = useMemo(
    () => buildSections(access, counts),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [access, counts, locale],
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

  // Items locked by the plan keep their link (the page shows its own locked view) and draw the lock (G-52).
  const locked = useMemo(
    () =>
      new Map(
        NAV_ITEMS.filter((i) => isLocked(i, access)).map((i) => [
          hrefFor(i),
          {
            label: labelOf(i.label),
            reason: lockedReason(i) ?? m.lockedName(labelOf(i.label)),
          },
        ]),
      ),
    [access, m],
  );
  const renderLink = useCallback<ShellRenderLink>(
    (props) => <AppLink {...props} locked={locked.get(props.href)} />,
    [locked],
  );

  // The docs link opens the API reference and the help button lists the keyboard shortcuts.
  const shellMessages = useMemo(
    () => ({ docsLabel: m.docsLabel, helpLabel: m.helpLabel }),
    [m],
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
            toast.error(m.noTenantInOrganization);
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
        toast.error(m.switchTenantFailed(errorCopy(error).reason));
      }
    },
    [me, current, queryClient, toast, m, errorCopy],
  );

  const account = useMemo<ShellAccountData>(
    () => ({
      name: me.name || me.login || me.tenant.name,
      imageSrc: me.avatar_url,
      items: [
        {
          id: "profile",
          label:
            inviteCount > 0
              ? m.accountItemWithInvites(inviteCount)
              : m.accountItem,
          icon: "settings",
          href: PROFILE_HREF,
        },
        {
          id: "theme",
          label: theme === "dark" ? m.themeToLight : m.themeToDark,
          icon: theme === "dark" ? "sun" : "moon",
          onSelect: toggleTheme,
        },
        {
          id: "sign-out",
          label: m.signOut,
          icon: "sign-out",
          separatorBefore: true,
          onSelect: () => void signOut(queryClient),
        },
      ],
    }),
    [me, theme, toggleTheme, queryClient, m, inviteCount],
  );

  // The scope switcher can't be built without these: when the backend is down the frame gives way to the
  // unavailable page (bare, there is no menu to keep).
  const down = [organizations, tenants].find(
    (q) => q.isError && isOutage(q.error),
  );
  if (down) {
    return (
      <UnavailablePage
        chrome="bare"
        onRetry={() => {
          void organizations.refetch();
          void tenants.refetch();
        }}
      />
    );
  }

  return (
    <ShellChromeProvider value>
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
        messages={shellMessages}
      >
        {children}
      </Shell>
      {settled || paletteOpen ? (
        <Suspense fallback={null}>
          <AppCommandPalette
            open={paletteOpen}
            onOpenChange={setPaletteOpen}
            access={access}
            tenantName={me.tenant.name}
          />
        </Suspense>
      ) : null}
      {settled ? (
        <Suspense fallback={null}>
          <KeyboardShortcutSheet />
        </Suspense>
      ) : null}
    </ShellChromeProvider>
  );
}
