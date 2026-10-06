import {
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { Trans } from "@lingui/react/macro";

import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
import { resolveZone } from "@/components/datetime-picker";
import { EmptyState } from "@/components/empty-state";
import { Icon } from "@/components/icon";
import { InlineAlert } from "@/components/inline-alert";
import {
  PageHeader,
  PageHeaderActions,
  PageHeaderBadges,
  PageHeaderDescription,
  PageHeaderTitle,
} from "@/components/page-header";
import { Table, type TableSort } from "@/components/table";
import { useToast } from "@/components/toast";
import {
  Toolbar,
  ToolbarAction,
  ToolbarFilter,
  ToolbarSearch,
  type AppliedFilter,
} from "@/components/toolbar";
import { useAnnounce } from "@/hooks";

import { APIError } from "../../lib/api";
import { useApiErrorCopy } from "../../lib/api-error-copy";
import { useAuth } from "../../lib/auth";
import { TenantName } from "../../lib/tenant-name";
import {
  useMemberSessions,
  useMembersLedger,
  usePendingInvites,
  useRevokeMemberSession,
  useTenantTokens,
  useUserTokens,
} from "../../lib/queries/members";
import { useTenantRoles } from "../../lib/queries/roles";
import { planAllows, useEntitlements } from "../../lib/queries/shell";
import type {
  MemberInvite,
  MemberSession,
  TenantUser,
} from "../../lib/types-members";
import { useTimeZonePreference } from "../../lib/use-time-zone";
import type { FilterOption } from "../activity/filter-options";
import { FilterMulti } from "../activity/filters";
import { asList, useQueryText } from "../registry-common/use-query-text";
import { memberColumns } from "./columns";
import { InvitesSection } from "./invites-section";
import {
  AddMemberDialog,
  ChangeRoleDialog,
  RemoveMemberDialog,
  RevokeInviteDialog,
  SignOutDialog,
} from "./member-dialogs";
import {
  MemberDrawer,
  type SessionsState,
  type TokensState,
} from "./member-drawer";
import {
  ACTIVITY_BUCKETS,
  adminCount,
  appliedFilterCount,
  applyFilters,
  effectiveSort,
  membersQuery,
  roleOptions,
  rolesPresent,
  seatState,
  sortMembers,
  tokensFor,
} from "./members-model";
import {
  joinList,
  splitList,
  type AddMode,
  type MembersSearch,
  type SortKey,
} from "./members-state";
import { MEMBERS_ROUTE_KEY, useMembersMessages } from "./members.messages";

export interface MembersProps {
  /** The URL's params: search, filters, sort, the open member and the dialogs. */
  search: MembersSearch;
  /** Merge these into the URL (a key set to undefined is removed). `replace` rewrites the entry instead of pushing. */
  onSearchChange: (
    patch: Partial<MembersSearch>,
    options?: { replace?: boolean },
  ) => void;
  /** The Roles page's path (the nav entry), for the link from a member's role. */
  rolesPath: string;
  /** The Tokens page's path; absent while that page is not built. */
  tokensPath: string | undefined;
}

/**
 * Access > Members: the tenant's people as one ledger with a role each. A row opens an inspector drawer (role, last
 * activity, attributed tokens, revoke sessions, remove); Add, Change role and Remove are dialogs. The API pages
 * members and has no search, so search and filters read the pages (bounded) and run here. Plain props, not the router.
 * See ./README.md.
 */
export function Members({
  search,
  onSearchChange,
  rolesPath,
  tokensPath,
}: MembersProps) {
  const t = useMembersMessages();
  const apiCopy = useApiErrorCopy();
  const { me } = useAuth();
  const tenant = me.tenant.name;
  const toast = useToast();
  const announce = useAnnounce();
  const activityOptions: FilterOption[] = useMemo(
    () =>
      ACTIVITY_BUCKETS.map((value) => ({
        value,
        label:
          value === "recent"
            ? t.activityRecent
            : value === "stale"
              ? t.activityStale
              : t.activityNever,
      })),
    [t],
  );
  const has = (p: string) => me.permissions.includes(p);
  const canRead = has("users:read");
  const canWrite = has("users:write");
  const canRevoke = has("sessions:revoke");
  const canReadTokens = has("tokens:read");
  const canReadRoles = has("roles:read");
  const tenantId = me.tenant.id;
  const [zone] = useTimeZonePreference();
  const iana = resolveZone(zone);

  const entitlements = useEntitlements(me.organization.id);
  const customRoles = planAllows(entitlements.data, "custom_roles");
  const rolesQuery = useTenantRoles(
    tenantId,
    canRead && canReadRoles && customRoles,
  );
  const options = useMemo(
    () => roleOptions(rolesQuery.data),
    [rolesQuery.data],
  );

  const sort = effectiveSort(search);
  const roleFilter = splitList(search.role);
  const activityFilter = splitList(search.activity);
  const applied = appliedFilterCount(search);
  const query = useMemo(
    () => membersQuery(search),
    // The query is a function of these URL params only.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [search.q, search.role, search.activity, search.sort, search.dir],
  );
  const ledger = useMembersLedger(
    tenantId,
    canRead,
    query,
    applied > 0 || search.sort !== undefined,
  );
  // A newer server filters, sorts and pages the list itself, guards the last admin and escalation, and revokes access on
  // removal; an older one does none of that, so the page keeps its own filtering and guards for it.
  const enhanced = ledger.enhanced;
  const seat = seatState(entitlements.data ?? undefined);
  const invitesQuery = usePendingInvites(tenantId, canRead);
  const rows = ledger.rows;
  // With a filter on, a server-filtered list is a subset: the "only admin" rules need the whole list.
  const complete =
    ledger.isSuccess && !ledger.hasMore && (!enhanced || applied === 0);
  const soleAdminId =
    complete && adminCount(rows) === 1
      ? rows.find((u) => u.role === "admin")?.id
      : undefined;

  const [removing, setRemoving] = useState<TenantUser | null>(null);
  const [signingOut, setSigningOut] = useState<TenantUser | null>(null);
  const [revokingInvite, setRevokingInvite] = useState<MemberInvite | null>(
    null,
  );

  useLayoutEffect(() => {
    const previous = document.title;
    document.title = t.documentTitle;
    return () => {
      document.title = previous;
    };
  }, [t.documentTitle]);

  const forbidden =
    !canRead ||
    (ledger.error instanceof APIError && ledger.error.status === 403);
  const status = forbidden
    ? "ready"
    : ledger.isError
      ? "error"
      : ledger.isPending
        ? "loading"
        : "ready";

  const now = Date.now();
  const filtered = useMemo(
    () =>
      enhanced
        ? rows
        : sortMembers(
            applyFilters(rows, search, now),
            sort.key,
            sort.direction,
          ),
    // `now` moves only with the data: the buckets are days wide.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [enhanced, rows, search, sort.key, sort.direction],
  );

  const roleFilterOptions: FilterOption[] = useMemo(() => {
    const names = new Set<string>();
    for (const o of options) names.add(o.name);
    for (const o of rolesPresent(rows)) names.add(o.name);
    return [...names].map((value) => ({ value, label: t.roleName(value) }));
  }, [options, rows, t]);

  const [text, setText] = useQueryText(search.q, (q) =>
    onSearchChange({ q }, { replace: true }),
  );
  const change = (patch: Partial<MembersSearch>) => onSearchChange(patch);
  const clearAll = () => {
    setText("");
    change({ q: undefined, role: undefined, activity: undefined });
  };

  const closeOverlays = {
    member: undefined,
    edit: undefined,
    new: undefined,
  } as const;
  const onOpen = (id: string) =>
    onSearchChange({ ...closeOverlays, member: id });
  const onAdd = (mode: AddMode = "github") =>
    onSearchChange({ ...closeOverlays, new: mode });
  const onCloseOverlay = () =>
    onSearchChange({ ...closeOverlays }, { replace: true });

  const chips: AppliedFilter[] = [
    ...roleFilter.map((v) => ({
      id: `role:${v}`,
      label: t.chip(t.filterRole, t.roleName(v)),
      onRemove: () =>
        change({ role: joinList(roleFilter.filter((x) => x !== v)) }),
    })),
    ...activityFilter.map((v) => ({
      id: `activity:${v}`,
      label: t.chip(
        t.filterActivity,
        activityOptions.find((o) => o.value === v)?.label ?? v,
      ),
      onRemove: () =>
        change({
          activity: joinList(activityFilter.filter((x) => x !== v)),
        }),
    })),
    ...(search.q?.trim()
      ? [
          {
            id: "q",
            label: t.searchChip(search.q.trim()),
            onRemove: () => {
              setText("");
              change({ q: undefined });
            },
          },
        ]
      : []),
  ];

  // Announce the count once per distinct result (never on the first load: the table says it itself).
  const lastCount = useRef<string | null>(null);
  const shownCount = ledger.total ?? filtered.length;
  useEffect(() => {
    if (status !== "ready" || forbidden) return;
    const key = `${shownCount}:${applied}`;
    if (lastCount.current !== null && lastCount.current !== key)
      announce(t.resultAnnouncement(shownCount), {
        politeness: "polite",
        key: "members:count",
      });
    lastCount.current = key;
  }, [status, forbidden, shownCount, applied, announce, t]);

  const copyEmail = async (u: TenantUser) => {
    try {
      await navigator.clipboard.writeText(u.email);
      toast.success(t.copiedEmail);
    } catch {
      toast.error(t.copyFailed);
    }
  };

  const columns = useMemo(
    () =>
      memberColumns({
        messages: t,
        zone: iana,
        selfId: me.user_id,
        canWrite,
        canRevoke,
        soleAdminId,
        enhanced,
        onOpen: (u) => onOpen(u.id),
        onChangeRole: (u) => onSearchChange({ edit: u.id }),
        onSignOut: setSigningOut,
        onRemove: setRemoving,
        onCopyEmail: (u) => void copyEmail(u),
      }),
    // The callbacks are stable enough for a render-scoped memo; the data they close over is in the deps.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [t, iana, me.user_id, canWrite, canRevoke, soleAdminId, enhanced],
  );

  // A member opened in the drawer stays available while a filter moves them out of the loaded rows.
  const [seen, setSeen] = useState<ReadonlyMap<string, TenantUser>>(
    () => new Map(),
  );
  useEffect(() => {
    setSeen((prev) => {
      let next: Map<string, TenantUser> | null = null;
      for (const u of rows)
        if (prev.get(u.id) !== u) (next ??= new Map(prev)).set(u.id, u);
      return next ?? prev;
    });
  }, [rows]);
  const find = (id: string | undefined) =>
    id ? (rows.find((u) => u.id === id) ?? seen.get(id)) : undefined;
  const selected = find(search.member);
  const editing = find(search.edit);
  const creating = search.new !== undefined;
  const linked = search.member ?? search.edit;
  // A newer server pages: a linked member beyond the loaded pages is looked for, a page at a time.
  useEffect(() => {
    if (
      enhanced &&
      linked !== undefined &&
      !selected &&
      ledger.hasMore &&
      !ledger.isFetchingNextPage &&
      rows.length < 5000
    )
      ledger.loadMore();
  }, [enhanced, linked, selected, ledger, rows.length]);
  // Not in what was read: gone, unless more pages simply have not been reached.
  const missing =
    search.member !== undefined &&
    !selected &&
    (!enhanced || applied === 0) &&
    ledger.isSuccess &&
    !ledger.isFetching &&
    !ledger.hasMore;

  const legacyTokens = useTenantTokens(
    tenantId,
    canReadTokens && !enhanced && selected !== undefined,
  );
  const userTokens = useUserTokens(
    tenantId,
    selected?.id ?? "",
    canReadTokens && enhanced && selected !== undefined,
  );
  const tokensQuery = enhanced ? userTokens : legacyTokens;
  const tokensState: TokensState = !canReadTokens
    ? { kind: "needs-permission" }
    : tokensQuery.isError
      ? { kind: "error" }
      : tokensQuery.data && selected
        ? {
            kind: "ready",
            tokens: enhanced
              ? tokensQuery.data.rows
              : tokensFor(tokensQuery.data.rows, selected.id),
            truncated: tokensQuery.data.truncated,
          }
        : { kind: "loading" };

  const sessionsQuery = useMemberSessions(
    tenantId,
    selected?.id ?? "",
    enhanced && canRead && selected !== undefined,
  );
  const sessionsState: SessionsState | undefined = !enhanced
    ? undefined
    : sessionsQuery.isError
      ? sessionsQuery.error instanceof APIError &&
        sessionsQuery.error.status === 404
        ? { kind: "unavailable" }
        : { kind: "error" }
      : sessionsQuery.data
        ? { kind: "ready", sessions: sessionsQuery.data }
        : { kind: "loading" };
  const endSession = useRevokeMemberSession(tenantId, selected?.id ?? "");
  const [endingSession, setEndingSession] = useState<string | undefined>();
  const onEndSession = (s: MemberSession) => {
    setEndingSession(s.id);
    endSession
      .mutateAsync(s.id)
      .then(() => toast.success(t.endedSession))
      .catch((e: unknown) =>
        toast.error(
          t.endSessionFailed(
            e instanceof APIError && e.status === 404
              ? t.endSessionGone
              : apiCopy(e).reason,
          ),
        ),
      )
      .finally(() => setEndingSession(undefined));
  };

  const rolePathFor = (role: string) => {
    const id = options.find((o) => o.name === role)?.id;
    return id ? `${rolesPath}?role=${encodeURIComponent(id)}` : undefined;
  };

  const empty =
    applied > 0
      ? {
          variant: "no-match" as const,
          title: t.noMatchTitle,
          activeFilterCount: applied,
          onClearFilters: clearAll,
        }
      : {
          variant: "no-data" as const,
          title: t.emptyTitle,
          description: t.emptyDescription,
          ...(canWrite
            ? { action: { label: t.addAction, onSelect: () => onAdd() } }
            : {}),
        };

  const addAction = {
    id: "add-member",
    label: t.addAction,
    onSelect: () => onAdd(),
    ...(!canWrite
      ? { unavailable: { reason: t.needsWrite } }
      : seat?.full
        ? { unavailable: { reason: t.atSeatLimit(seat.max) } }
        : {}),
  };
  const firstUse =
    canWrite && status === "ready" && rows.length === 0 && applied === 0;

  let body: ReactNode;
  if (forbidden) {
    body = (
      <EmptyState
        variant="no-permission"
        level={2}
        title={t.noPermissionTitle}
        description={t.noPermissionDescription}
      />
    );
  } else {
    body = (
      <>
        <Toolbar
          aria-label={t.filtersLabel}
          density="compact"
          sticky
          status={status === "loading" ? "loading" : "ready"}
          applied={chips}
          onClearAll={clearAll}
        >
          <ToolbarSearch
            aria-label={t.searchLabel}
            placeholder={
              enhanced ? t.searchPlaceholderServer : t.searchPlaceholder
            }
            query={text}
            onQueryChange={setText}
          />
          <ToolbarFilter
            id="role"
            priority={1}
            label={t.filterRole}
            value={roleFilter}
            onValueChange={(v) => change({ role: joinList(asList(v)) })}
          >
            {({ value, onValueChange }) => (
              <FilterMulti
                badge={false}
                label={t.filterRole}
                options={roleFilterOptions}
                value={asList(value)}
                onValueChange={onValueChange}
              />
            )}
          </ToolbarFilter>
          <ToolbarFilter
            id="activity"
            priority={2}
            label={t.filterActivity}
            value={activityFilter}
            onValueChange={(v) => change({ activity: joinList(asList(v)) })}
          >
            {({ value, onValueChange }) => (
              <FilterMulti
                badge={false}
                label={t.filterActivity}
                options={activityOptions}
                value={asList(value)}
                onValueChange={onValueChange}
              />
            )}
          </ToolbarFilter>
          <ToolbarAction
            priority={1}
            action={{
              id: "refresh",
              label: t.refreshAction,
              variant: "ghost",
              leading: <Icon name="retry" size={16} />,
              onSelect: () => {
                void ledger.refetch();
                void invitesQuery.refetch();
              },
            }}
          />
        </Toolbar>

        {ledger.truncated ? (
          <InlineAlert tone="warning" insertion="dynamic">
            {t.truncated(rows.length)}
          </InlineAlert>
        ) : null}
        {missing ? (
          <InlineAlert
            tone="warning"
            insertion="dynamic"
            title={t.notFoundTitle}
            action={{ label: t.notFoundAction, onClick: onCloseOverlay }}
          >
            {t.notFoundDescription}
          </InlineAlert>
        ) : null}

        <h2 className="sr-only">{t.resultsHeading}</h2>
        <Table
          variant="ledger"
          aria-label={t.tableLabel}
          columns={columns}
          rows={filtered}
          getRowLabel={(u) =>
            u.role
              ? t.rowLabel(u.email, t.roleName(u.role))
              : t.rowLabelNoRole(u.email)
          }
          onRowActivate={(u) => onOpen(u.id)}
          sort={sort}
          onSortChange={(next: TableSort | null) =>
            change(
              next
                ? { sort: next.key as SortKey, dir: next.direction }
                : { sort: undefined, dir: undefined },
            )
          }
          {...(status === "error"
            ? {
                status: "error" as const,
                error: {
                  message: t.loadFailed(apiCopy(ledger.error).reason),
                  onRetry: () => void ledger.refetch(),
                },
              }
            : { status })}
          refreshing={ledger.isFetching && !ledger.isPending}
          scroll="self"
          className="max-h-[36rem] isolate"
          empty={empty}
        />
        {ledger.hasMore && status === "ready" ? (
          <div
            data-slot="members-paging"
            className="flex flex-wrap items-center gap-3"
          >
            <span className="text-small text-fg-muted">
              {enhanced && ledger.total !== undefined
                ? t.showingOfTotal(rows.length, ledger.total)
                : applied > 0
                  ? t.loadMoreHint
                  : t.showingOf(rows.length)}
            </span>
            <Button
              onClick={ledger.loadMore}
              loading={ledger.isFetchingNextPage}
            >
              {ledger.isFetchingNextPage ? t.loadingMore : t.loadMore}
            </Button>
          </div>
        ) : null}

        <InvitesSection
          invites={invitesQuery.data ?? []}
          status={
            invitesQuery.isError
              ? "error"
              : invitesQuery.isPending
                ? "loading"
                : "ready"
          }
          members={rows}
          zone={iana}
          canWrite={canWrite}
          error={invitesQuery.error}
          onRetry={() => void invitesQuery.refetch()}
          onRevoke={setRevokingInvite}
        />
      </>
    );
  }

  return (
    <div data-slot="members" className="flex min-w-0 flex-col gap-4">
      <PageHeader variant="list" routeKey={MEMBERS_ROUTE_KEY}>
        <PageHeaderTitle>{t.pageTitle}</PageHeaderTitle>
        {seat ? (
          <PageHeaderBadges
            chips={[
              <Chip key="seats" title={t.seatsNote}>
                {t.seats(seat.used, seat.max)}
              </Chip>,
            ]}
          />
        ) : null}
        <PageHeaderDescription>
          <Trans
            id="members.description"
            comment="Page description under the Members heading. The placeholder is the tenant name, shown emphasized."
          >
            Members are the people with access to the{" "}
            <TenantName>{tenant}</TenantName> tenant. Each has one role, which
            decides what they can do.
          </Trans>
        </PageHeaderDescription>
        {!forbidden ? (
          // The first-run empty state carries its own primary Add: the header's steps back to secondary (EMP-02).
          <PageHeaderActions
            {...(firstUse
              ? { secondary: [addAction] }
              : { primary: addAction })}
          />
        ) : null}
      </PageHeader>
      {body}

      {!forbidden && canWrite ? (
        <AddMemberDialog
          open={creating}
          mode={search.new ?? "github"}
          onModeChange={(mode) =>
            onSearchChange({ new: mode }, { replace: true })
          }
          onOpenChange={(open) => {
            if (!open) onCloseOverlay();
          }}
          tenantId={tenantId}
          tenantName={me.tenant.name}
          roles={options}
          members={rows}
          invites={invitesQuery.data ?? []}
          enhanced={enhanced}
        />
      ) : null}

      {!forbidden && canWrite && editing ? (
        <ChangeRoleDialog
          member={editing}
          tenantId={tenantId}
          tenantName={me.tenant.name}
          roles={options}
          selfId={me.user_id}
          members={rows}
          complete={complete}
          enhanced={enhanced}
          onClose={() => onSearchChange({ edit: undefined }, { replace: true })}
          onSaved={() => onSearchChange({ edit: undefined }, { replace: true })}
        />
      ) : null}

      {!forbidden && selected && !creating ? (
        <MemberDrawer
          member={selected}
          tenantName={me.tenant.name}
          zone={iana}
          isSelf={selected.id === me.user_id}
          rolePath={rolePathFor(selected.role)}
          tokens={tokensState}
          tokensPath={tokensPath}
          sessions={sessionsState}
          endingSessionId={endingSession}
          onEndSession={onEndSession}
          canWrite={canWrite}
          canRevoke={canRevoke}
          soleAdmin={selected.id === soleAdminId}
          onClose={onCloseOverlay}
          onChangeRole={() => onSearchChange({ edit: selected.id })}
          onSignOut={() => setSigningOut(selected)}
          onRemove={() => setRemoving(selected)}
        />
      ) : null}

      {!forbidden && canRevoke && signingOut ? (
        <SignOutDialog
          member={signingOut}
          tenantId={tenantId}
          tenantName={me.tenant.name}
          own={signingOut.id === me.user_id}
          onClose={() => setSigningOut(null)}
        />
      ) : null}

      {!forbidden && canWrite && removing ? (
        <RemoveMemberDialog
          member={removing}
          tenantId={tenantId}
          tenantName={me.tenant.name}
          canRevoke={canRevoke}
          enhanced={enhanced}
          onClose={() => setRemoving(null)}
          onDone={(m) => {
            if (search.member === m.id) onCloseOverlay();
            setRemoving(null);
          }}
        />
      ) : null}

      {!forbidden && canWrite && revokingInvite ? (
        <RevokeInviteDialog
          invite={revokingInvite}
          tenantId={tenantId}
          tenantName={me.tenant.name}
          onClose={() => setRevokingInvite(null)}
        />
      ) : null}
    </div>
  );
}
