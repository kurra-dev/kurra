import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { Trans } from "@lingui/react/macro";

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
import { LEDGER_MAX_H } from "../../lib/ledger-height";
import { useApiErrorCopy } from "../../lib/api-error-copy";
import { useAuth } from "../../lib/auth";
import { APP_BASE } from "../../lib/paths";
import { useOrgMembers } from "../../lib/queries/activity";
import { useOrgTenantsLedger } from "../../lib/queries/org-tenants";
import {
  shellApi,
  useEntitlements,
  useMyTenantsInOrg,
} from "../../lib/queries/shell";
import { useSsoConnections } from "../../lib/queries/sso";
import { OrganizationName } from "../../lib/tenant-name";
import { useDocumentTitle } from "../../lib/use-document-title";
import { useTimeZonePreference } from "../../lib/use-time-zone";
import { FilterMulti } from "../activity/filters";
import { SSO_READ } from "../org-settings/sso/sso-model";
import { asList, useQueryText } from "../registry-common/use-query-text";
import { tenantColumns, type RowGates } from "./columns";
import { DeleteTenantDialog } from "./delete-dialog";
import { PurgeTenantDialog } from "./purge-dialog";
import { TenantDrawer } from "./tenant-drawer";
import {
  AddTenantDialog,
  GrantAccessDialog,
  RenameTenantDialog,
  RestoreTenantDialog,
} from "./tenant-dialogs";
import {
  appliedFilterCount,
  applyFilters,
  effectiveSort,
  GRANT_ROLES,
  grantCandidates,
  quotaState,
  sortRows,
  tenantRows,
  type TenantRow,
} from "./tenants-model";
import { PERM_READ, type SortKey, type TenantsSearch } from "./tenants-state";
import { TENANTS_ROUTE_KEY, useTenantsMessages } from "./tenants.messages";

const PERM_WRITE = "org_tenants:write";
const NO_ROLES: readonly string[] = [];

export interface TenantsProps {
  /** The URL's params: search, sort, the open tenant and the dialogs. */
  search: TenantsSearch;
  /** Merge these into the URL (a key set to undefined is removed). `replace` rewrites the entry instead of pushing. */
  onSearchChange: (
    patch: Partial<TenantsSearch>,
    options?: { replace?: boolean },
  ) => void;
  /** Full navigation after a switch (every cached query is tenant scoped). Defaults to `window.location.assign`. */
  navigate?: (path: string) => void;
}

const assign = (path: string) => window.location.assign(path);

/**
 * Organization > Tenants: the organization's tenants as one ledger. A row opens an inspector; Add, Rename and Give access are
 * dialogs; Delete is a typed confirmation, and is never offered for the tenant the person is working in. Nothing is requested
 * without org_tenants:read. Plain props, not the router. See ./README.md.
 */
export function Tenants({
  search,
  onSearchChange,
  navigate = assign,
}: TenantsProps) {
  const t = useTenantsMessages();
  const errorCopy = useApiErrorCopy();
  const { me } = useAuth();
  const toast = useToast();
  const announce = useAnnounce();
  const orgId = me.organization.id;
  const orgName = me.organization.name;
  // Null for an organization session: no row is the current tenant.
  const currentId = me.tenant?.id ?? null;
  const has = (p: string) => me.permissions.includes(p);
  const canRead = has(PERM_READ);
  const canWrite = has(PERM_WRITE);
  const [zone] = useTimeZonePreference();
  const iana = resolveZone(zone);

  const tenants = useOrgTenantsLedger(orgId, canRead);
  const showRemoved = search.removed === "show";
  // The removed tenants are a second read, so toggling the filter never blanks the live list.
  const withRemoved = useOrgTenantsLedger(orgId, canRead && showRemoved, true);
  const listing = showRemoved && withRemoved.isSuccess ? withRemoved : tenants;
  const people = useOrgMembers(orgId, canRead);
  const mine = useMyTenantsInOrg(orgId);
  const entitlements = useEntitlements(orgId);
  // With single sign-on on, each tenant's sign-in rules decide who gets in, so Give access is not offered: a grant by
  // hand would sit beside the rules and contradict them.
  const ssoConnections = useSsoConnections(orgId, has(SSO_READ));
  const ssoDecides = ssoConnections.data?.some((c) => c.enabled) ?? false;

  useDocumentTitle(t.documentTitle);

  const forbidden =
    !canRead ||
    (tenants.error instanceof APIError && tenants.error.status === 403);
  const status = forbidden
    ? "ready"
    : tenants.isError
      ? "error"
      : tenants.isPending
        ? "loading"
        : "ready";

  const listed = listing.data?.tenants;
  const rows = useMemo(() => tenantRows(listed ?? []), [listed]);
  // The people list matters for Give access.
  const peopleFailed = people.isError;
  // "Add me as" needs a person (not a machine token). Managing tenants is the organization owner's authority over
  // every tenant's access, so any system role may be picked, whatever role the person holds in their current tenant.
  // With single sign-on on, the sign-in rules decide that instead, and the server refuses the grant.
  const canAddSelf = canWrite && Boolean(me.user_id) && !ssoDecides;
  const grantable = canAddSelf ? GRANT_ROLES : NO_ROLES;
  const accountIds = useMemo(
    () => (mine.isSuccess ? new Set(mine.data.map((x) => x.id)) : undefined),
    [mine.isSuccess, mine.data],
  );

  // Removed tenants do not count toward the limit: use the live list's own count.
  const liveCount = tenants.data ? tenants.data.total : 0;
  const quota = tenants.isSuccess
    ? quotaState(liveCount, entitlements.data?.max_tenants)
    : null;

  const sort = effectiveSort(search);
  const filtered = useMemo(
    () => sortRows(applyFilters(rows, search), sort.key, sort.direction),
    [rows, search, sort.key, sort.direction],
  );
  const applied = appliedFilterCount(search);

  const [text, setText] = useQueryText(search.q, (q) =>
    onSearchChange({ q }, { replace: true }),
  );
  const clearAll = () => {
    setText("");
    onSearchChange({ q: undefined, removed: undefined });
  };

  const [deleting, setDeleting] = useState<TenantRow | null>(null);
  const justCreated = useRef(false);
  const switching = useRef(false);

  const onOpen = (id: string) =>
    onSearchChange({
      tenant: id,
      new: undefined,
      rename: undefined,
      grant: undefined,
      restore: undefined,
      purge: undefined,
    });
  const onAdd = () =>
    onSearchChange({
      // A word, not "1": the router would parse a number and write it back quoted.
      new: "add",
      tenant: undefined,
      rename: undefined,
      grant: undefined,
      restore: undefined,
      purge: undefined,
    });
  const onCloseOverlay = () =>
    onSearchChange(
      {
        tenant: undefined,
        new: undefined,
        rename: undefined,
        grant: undefined,
        restore: undefined,
        purge: undefined,
      },
      { replace: true },
    );
  const onCloseDialog = (key: "rename" | "grant" | "restore" | "purge") =>
    onSearchChange({ [key]: undefined }, { replace: true });

  const onSwitch = async (row: TenantRow) => {
    if (switching.current) return;
    switching.current = true;
    try {
      await shellApi.switchTenant(row.id);
      // Every cached query is tenant scoped: leave with a full navigation, to this page without its overlays.
      navigate(`${APP_BASE}/organization/tenants`);
    } catch (error) {
      switching.current = false;
      toast.error(t.switchFailed(errorCopy(error).reason));
    }
  };

  const copySlug = async (row: TenantRow) => {
    try {
      await navigator.clipboard.writeText(row.slug);
      toast.success(t.copiedSlug);
    } catch {
      toast.error(t.copyFailed);
    }
  };

  const candidatesFor = (id: string) =>
    people.isSuccess ? grantCandidates(people.data, id) : [];
  const gatesFor = (row: TenantRow): RowGates => {
    const isCurrent = row.id === currentId;
    return {
      rename: canWrite ? undefined : t.needsWrite,
      switch: isCurrent
        ? t.switchCurrent
        : accountIds && !accountIds.has(row.id)
          ? t.switchNoAccount
          : undefined,
      grant: !canWrite
        ? t.needsWrite
        : peopleFailed
          ? t.grantNeedsPeople
          : people.isSuccess && candidatesFor(row.id).length === 0
            ? t.noCandidates
            : undefined,
      delete: !canWrite
        ? t.needsWrite
        : isCurrent
          ? t.deleteCurrent
          : undefined,
      restore: !canWrite
        ? t.needsWrite
        : quota?.full
          ? t.atLimit(quota.max)
          : undefined,
      purge: canWrite ? undefined : t.needsWrite,
    };
  };

  const chips: AppliedFilter[] = [
    ...(search.q?.trim()
      ? [
          {
            id: "q",
            label: t.searchChip(search.q.trim()),
            onRemove: () => {
              setText("");
              onSearchChange({ q: undefined });
            },
          },
        ]
      : []),
    ...(showRemoved
      ? [
          {
            id: "removed",
            label: t.removedChip,
            onRemove: () => onSearchChange({ removed: undefined }),
          },
        ]
      : []),
  ];

  // A purge finishes in the background: when a tenant that was purging drops out of the polled removed list, say so.
  const purgingSeen = useRef(new Map<string, string>());
  const removedData = withRemoved.data;
  useEffect(() => {
    if (!showRemoved || !removedData) {
      purgingSeen.current.clear();
      return;
    }
    const now = new Map<string, string>();
    for (const x of removedData.tenants)
      if (x.purge_started_at) now.set(x.id, x.name);
    const present = new Set(removedData.tenants.map((x) => x.id));
    for (const [id, name] of purgingSeen.current) {
      if (present.has(id)) continue;
      toast.success(t.purged(name));
      if (search.tenant === id) onCloseOverlay();
    }
    purgingSeen.current = now;
    // Only a new read of the removed list matters here.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [removedData, showRemoved]);

  // Announce the count once per distinct result (never on the first load: the table says it itself).
  const lastCount = useRef<string | null>(null);
  useEffect(() => {
    if (status !== "ready" || forbidden) return;
    const key = `${filtered.length}:${applied}`;
    if (lastCount.current !== null && lastCount.current !== key)
      announce(t.resultAnnouncement(filtered.length), {
        politeness: "polite",
        key: "tenants:count",
      });
    lastCount.current = key;
  }, [status, forbidden, filtered.length, applied, announce, t]);

  const columns = useMemo(
    () =>
      tenantColumns({
        messages: t,
        zone: iana,
        currentId,
        gates: gatesFor,
        onOpen: (row) => onOpen(row.id),
        onRename: (row) => onSearchChange({ rename: row.id }),
        onSwitch: (row) => void onSwitch(row),
        ...(ssoDecides
          ? {}
          : { onGrant: (row: TenantRow) => onSearchChange({ grant: row.id }) }),
        onDelete: setDeleting,
        onRestore: (row) => onSearchChange({ restore: row.id }),
        onPurge: (row) => onSearchChange({ purge: row.id }),
        onCopySlug: (row) => void copySlug(row),
      }),
    // The callbacks are stable enough for a render-scoped memo; the data they close over is in the deps.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [
      t,
      iana,
      currentId,
      quota?.full,
      canWrite,
      accountIds,
      people.data,
      peopleFailed,
      people.isSuccess,
      ssoDecides,
    ],
  );

  const find = (id: string | undefined) =>
    id ? rows.find((r) => r.id === id) : undefined;
  const selected = find(search.tenant);
  const renaming = find(search.rename);
  const granting = ssoDecides ? undefined : find(search.grant);
  const restoring = find(search.restore);
  const purging = find(search.purge);
  const creating = search.new !== undefined;
  const wanted =
    search.tenant ??
    search.rename ??
    search.grant ??
    search.restore ??
    search.purge;
  const missing =
    wanted !== undefined &&
    listing.isSuccess &&
    !listing.isFetching &&
    !(showRemoved && withRemoved.isFetching) &&
    !find(wanted);

  const addUnavailable = !canWrite
    ? t.needsWrite
    : quota?.full
      ? t.atLimit(quota.max)
      : undefined;
  const addAction = {
    id: "add-tenant",
    label: t.addAction,
    onSelect: onAdd,
    ...(addUnavailable ? { unavailable: { reason: addUnavailable } } : {}),
  };
  const firstUse =
    canWrite && status === "ready" && rows.length === 0 && applied === 0;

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
          ...(canWrite && !addUnavailable
            ? { action: { label: t.addAction, onSelect: onAdd } }
            : {}),
        };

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
            placeholder={t.searchPlaceholder}
            query={text}
            onQueryChange={setText}
          />
          <ToolbarFilter
            id="removed"
            priority={2}
            label={t.filterRemoved}
            value={showRemoved ? ["show"] : []}
            onValueChange={(v) =>
              onSearchChange({
                removed: asList(v).includes("show") ? "show" : undefined,
              })
            }
          >
            {({ value, onValueChange }) => (
              <FilterMulti
                badge={false}
                label={t.filterRemoved}
                options={[{ value: "show", label: t.filterRemovedOption }]}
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
                void tenants.refetch();
                if (showRemoved) void withRemoved.refetch();
                void people.refetch();
              },
            }}
          />
        </Toolbar>

        {showRemoved && withRemoved.isError && status === "ready" ? (
          <InlineAlert tone="warning" insertion="dynamic">
            <b>{t.loadErrorTitle}</b> {errorCopy(withRemoved.error).reason}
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
          getRowLabel={(row) =>
            row.id === currentId
              ? t.rowLabelCurrent(row.name, row.slug)
              : t.rowLabel(row.name, row.slug)
          }
          onRowActivate={(row) => onOpen(row.id)}
          sort={sort}
          onSortChange={(next: TableSort | null) =>
            onSearchChange(
              next
                ? { sort: next.key as SortKey, dir: next.direction }
                : { sort: undefined, dir: undefined },
            )
          }
          {...(status === "error"
            ? {
                status: "error" as const,
                error: {
                  message: (
                    <>
                      <b>{t.loadErrorTitle}</b>{" "}
                      {errorCopy(tenants.error).reason}
                    </>
                  ),
                  onRetry: () => void tenants.refetch(),
                },
              }
            : { status })}
          refreshing={
            (tenants.isFetching && !tenants.isPending) ||
            (showRemoved && withRemoved.isFetching)
          }
          scroll="self"
          className={`${LEDGER_MAX_H} isolate`}
          empty={empty}
        />
      </>
    );
  }

  return (
    <div data-slot="tenants" className="flex min-w-0 flex-col gap-4">
      <PageHeader variant="list" routeKey={TENANTS_ROUTE_KEY}>
        <PageHeaderTitle>{t.pageTitle}</PageHeaderTitle>
        {quota && !forbidden ? (
          <PageHeaderBadges
            chips={[
              <Chip key="tenants" title={t.tenantsChipNote}>
                {t.tenantsChip(quota.used, quota.max)}
              </Chip>,
            ]}
          />
        ) : null}
        <PageHeaderDescription>
          <Trans
            id="tenants.description"
            comment="Page description under the Tenants heading. A tenant is a workspace with its own registries, credentials and members. The placeholder is the organization name, shown emphasized."
          >
            Tenants are the workspaces of the{" "}
            <OrganizationName>{orgName}</OrganizationName> organization. Each
            has its own registries, credentials, members and bucket, and people
            switch between the ones they have an account in.
          </Trans>
        </PageHeaderDescription>
        {!forbidden ? (
          // The first-run empty state carries its own primary Add: the header's steps back to secondary.
          <PageHeaderActions
            {...(firstUse
              ? { secondary: [addAction] }
              : { primary: addAction })}
          />
        ) : null}
      </PageHeader>
      {body}

      {!forbidden && canWrite ? (
        <AddTenantDialog
          open={creating}
          onOpenChange={(open) => {
            if (open) return;
            // A successful add has already moved to the new tenant's drawer: closing must not undo that.
            if (justCreated.current) justCreated.current = false;
            else onCloseOverlay();
          }}
          orgId={orgId}
          orgName={orgName}
          grantable={grantable}
          ssoDecides={ssoDecides}
          onCreated={(created) => {
            justCreated.current = true;
            onSearchChange({ tenant: created.id, new: undefined });
          }}
        />
      ) : null}

      {!forbidden && canWrite && renaming ? (
        <RenameTenantDialog
          tenant={renaming}
          orgId={orgId}
          orgName={orgName}
          onClose={() => onCloseDialog("rename")}
          onSaved={() => onCloseDialog("rename")}
        />
      ) : null}

      {!forbidden && canWrite && purging?.removed ? (
        <PurgeTenantDialog
          key={purging.id}
          tenant={purging}
          orgId={orgId}
          orgName={orgName}
          onClose={() => onCloseDialog("purge")}
          // The tenant stays listed as purging until the server finishes.
          onDone={() => onCloseDialog("purge")}
        />
      ) : null}

      {!forbidden && canWrite && restoring?.removed && !restoring.purging ? (
        <RestoreTenantDialog
          key={restoring.id}
          tenant={restoring}
          orgId={orgId}
          orgName={orgName}
          grantable={grantable}
          onClose={() => onCloseDialog("restore")}
          onRestored={(restored) =>
            onSearchChange({ restore: undefined, tenant: restored.id })
          }
        />
      ) : null}

      {!forbidden && canWrite && granting ? (
        <GrantAccessDialog
          key={granting.id}
          tenant={granting}
          orgId={orgId}
          orgName={orgName}
          candidates={candidatesFor(granting.id)}
          peopleLoading={people.isPending}
          onClose={() => onCloseDialog("grant")}
          onGranted={() => onCloseDialog("grant")}
        />
      ) : null}

      {!forbidden && selected && !creating ? (
        <TenantDrawer
          tenant={selected}
          orgName={orgName}
          zone={iana}
          isCurrent={selected.id === currentId}
          quota={quota}
          noAccount={accountIds !== undefined && !accountIds.has(selected.id)}
          gates={gatesFor(selected)}
          onClose={onCloseOverlay}
          onRename={() => onSearchChange({ rename: selected.id })}
          onSwitch={() => void onSwitch(selected)}
          {...(ssoDecides
            ? {}
            : { onGrant: () => onSearchChange({ grant: selected.id }) })}
          onDelete={() => setDeleting(selected)}
          onRestore={() => onSearchChange({ restore: selected.id })}
          onPurge={() => onSearchChange({ purge: selected.id })}
        />
      ) : null}

      {!forbidden && canWrite && deleting ? (
        <DeleteTenantDialog
          tenant={deleting}
          orgId={orgId}
          orgName={orgName}
          onClose={() => setDeleting(null)}
          onDone={() => {
            if (search.tenant === deleting.id) onCloseOverlay();
            setDeleting(null);
          }}
        />
      ) : null}
    </div>
  );
}
