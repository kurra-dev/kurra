import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useLayoutEffect, useMemo, useRef } from "react";

import { resolveZone } from "@/components/datetime-picker";
import { EmptyState } from "@/components/empty-state";
import { Icon } from "@/components/icon";
import {
  PageHeader,
  PageHeaderDescription,
  PageHeaderTitle,
} from "@/components/page-header";
import { Pagination, usePageSize } from "@/components/pagination";
import { Table } from "@/components/table";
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
import { useOrgTenantList } from "../../lib/queries/activity";
import {
  orgBlockedKeys,
  useOrgBlockedArtifacts,
} from "../../lib/queries/org-blocked-artifacts";
import {
  BLOCK_DECISIONS,
  BLOCK_GATES,
  BLOCK_STATUSES,
} from "../../lib/types-blocked";
import { PACKAGE_SEARCH_ECOSYSTEMS } from "../../lib/types-packages";
import { useTimeZonePreference } from "../../lib/use-time-zone";
import { usePageTrail } from "../activity/activity-state";
import { FilterMulti } from "../activity/filters";
import {
  decisionLabel,
  gateLabel,
  joinList,
  packageIdentity,
  statusIsCustom,
  statusLabel,
  useBlockedColumns,
  useBlockedMessages,
} from "../blocked-packages";
import { ecosystemLabel } from "../package-browser/ecosystem-map";
import { asList, useQueryText } from "../registry-common/use-query-text";
import {
  orgAppliedFilterCount,
  orgSetSignature,
  resolveOrgBlockedFilters,
  type OrgBlockedSearch,
} from "./org-blocked-state";
import { useOrgBlockedMessages } from "./org-blocked-packages.messages";
import { OrgEntryDrawer } from "./org-entry-drawer";

export interface OrgBlockedPackagesProps {
  /** The URL's params: filters, search text, `after`, `limit` and the open entry. */
  search: OrgBlockedSearch;
  /** Merge these into the URL (a key set to undefined is removed). The route pushes, so Back undoes a change. */
  onSearchChange: (
    patch: Partial<OrgBlockedSearch>,
    options?: { replace?: boolean },
  ) => void;
}

const labelled = (values: readonly string[], label: (v: string) => string) =>
  values.map((value) => ({ value, label: label(value) }));

/**
 * Organization > Blocked packages: every tenant's refused package versions as one read-only ledger. Plain props, not
 * the router, so it tests without one; routes/_authenticated.organization.blocked.tsx supplies them. See ./README.md.
 */
export function OrgBlockedPackages({
  search,
  onSearchChange,
}: OrgBlockedPackagesProps) {
  const t = useBlockedMessages();
  const o = useOrgBlockedMessages();
  const apiError = useApiErrorCopy();
  const { me } = useAuth();
  const orgID = me.organization.id;
  const announce = useAnnounce();
  const queryClient = useQueryClient();
  const [zone] = useTimeZonePreference();
  const iana = resolveZone(zone);

  useLayoutEffect(() => {
    const previous = document.title;
    document.title = o.documentTitle;
    return () => {
      document.title = previous;
    };
  }, [o.documentTitle]);

  const canRead = me.permissions.includes("org_security:read");
  const tenants = useOrgTenantList(
    orgID,
    canRead && me.permissions.includes("org_tenants:read"),
  );
  const tenantList = useMemo(() => tenants.data ?? [], [tenants.data]);
  const tenantNames = useMemo(
    () => new Map(tenantList.map((x) => [x.id, x.name])),
    [tenantList],
  );
  const columns = useBlockedColumns(iana, {
    tenantNames,
    onOpenEntry: (e) => onSearchChange({ entry: e.id }),
  });

  // Once the tenants are known, an id that is not one of them is dropped (the server answers 422 for it).
  const filters = resolveOrgBlockedFilters(search);
  if (tenantList.length > 0)
    filters.tenant = filters.tenant.filter((id) => tenantNames.has(id));
  const applied = orgAppliedFilterCount(search);
  const { pageSize, onPageSizeChange } = usePageSize({
    tableId: "org-blocked-packages",
    personId: me.user_id,
    urlValue: search.limit === undefined ? undefined : String(search.limit),
  });
  const trail = usePageTrail(
    search.after,
    orgSetSignature(search, pageSize),
    pageSize,
  );

  const list = useOrgBlockedArtifacts(
    orgID,
    filters,
    search.after,
    pageSize,
    canRead,
  );
  const forbidden =
    !canRead || (list.error instanceof APIError && list.error.status === 403);

  const status = list.isError ? "error" : list.isPending ? "loading" : "ready";
  const refreshing = list.isPlaceholderData;
  const rows = list.data?.data ?? [];
  const meta = list.data?.meta;
  const next =
    meta?.has_more && meta.next_cursor ? { cursor: meta.next_cursor } : null;
  const showPagination =
    rows.length > 0 && (trail.previous !== null || next !== null);
  const openEntry = search.entry
    ? rows.find((e) => e.id === search.entry)
    : undefined;

  // Announce the count once per distinct page; zero is announced by the empty state itself.
  const lastAnnounced = useRef<unknown>(null);
  useEffect(() => {
    if (!list.data || list.isPlaceholderData) return;
    if (lastAnnounced.current === list.data) return;
    lastAnnounced.current = list.data;
    if (list.data.data.length === 0) return;
    announce(
      t.resultAnnouncement(list.data.data.length, list.data.meta.has_more),
      { politeness: "polite", key: "org-blocked-packages:count" },
    );
  });

  // Every change of a filter or the page size starts again from the first page.
  const change = (patch: Partial<OrgBlockedSearch>) =>
    onSearchChange({ ...patch, after: undefined });
  const [text, setText] = useQueryText(search.q, (q) =>
    onSearchChange({ q, after: undefined }, { replace: true }),
  );
  const clearAll = () => {
    setText("");
    change({
      status: undefined,
      gate: undefined,
      decision: undefined,
      ecosystem: undefined,
      tenant: undefined,
      q: undefined,
    });
  };
  const refresh = () => {
    void queryClient.invalidateQueries({
      queryKey: orgBlockedKeys.prefix(orgID),
    });
    if (search.after) onSearchChange({ after: undefined });
  };
  // Clearing every status means "any", which is written out: an empty value would fall back to active only.
  const setStatus = (v: readonly string[]) =>
    change({ status: joinList(v.length > 0 ? v : BLOCK_STATUSES) });
  const setList =
    (key: "gate" | "decision" | "ecosystem" | "tenant") =>
    (v: readonly string[]) =>
      change({ [key]: joinList(v) });

  const ecosystemOptions = labelled(
    [...new Set([...PACKAGE_SEARCH_ECOSYSTEMS, ...filters.ecosystem])],
    ecosystemLabel,
  );
  const tenantLabel = (id: string) => tenantNames.get(id) ?? id;
  const tenantOptions = labelled(
    [...new Set([...tenantList.map((x) => x.id), ...filters.tenant])],
    tenantLabel,
  );

  const chips: AppliedFilter[] = [];
  if (statusIsCustom(search))
    for (const v of filters.status)
      chips.push({
        id: `status:${v}`,
        label: t.chip(t.filterStatus, statusLabel(v)),
        onRemove: () => setStatus(filters.status.filter((x) => x !== v)),
      });
  for (const v of filters.tenant)
    chips.push({
      id: `tenant:${v}`,
      label: t.chip(o.filterTenant, tenantLabel(v)),
      onRemove: () => setList("tenant")(filters.tenant.filter((x) => x !== v)),
    });
  for (const v of filters.gate)
    chips.push({
      id: `gate:${v}`,
      label: t.chip(t.filterGate, gateLabel(v)),
      onRemove: () => setList("gate")(filters.gate.filter((x) => x !== v)),
    });
  for (const v of filters.decision)
    chips.push({
      id: `decision:${v}`,
      label: t.chip(t.filterDecision, decisionLabel(v)),
      onRemove: () =>
        setList("decision")(filters.decision.filter((x) => x !== v)),
    });
  for (const v of filters.ecosystem)
    chips.push({
      id: `ecosystem:${v}`,
      label: t.chip(t.filterEcosystem, ecosystemLabel(v)),
      onRemove: () =>
        setList("ecosystem")(filters.ecosystem.filter((x) => x !== v)),
    });
  if (search.q)
    chips.push({
      id: "q",
      label: t.searchChip(search.q),
      onRemove: () => {
        setText("");
        change({ q: undefined });
      },
    });

  const resultsRef = useRef<HTMLDivElement>(null);

  return (
    <div
      data-slot="org-blocked-packages"
      className="flex min-w-0 flex-col gap-4"
    >
      <PageHeader variant="list" routeKey={o.routeKey}>
        <PageHeaderTitle>{o.pageTitle}</PageHeaderTitle>
        <PageHeaderDescription>{o.description}</PageHeaderDescription>
      </PageHeader>

      {forbidden ? (
        <EmptyState
          variant="no-permission"
          level={2}
          title={o.noPermissionTitle}
          description={o.noPermissionDescription}
        />
      ) : (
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
              id="status"
              priority={1}
              label={t.filterStatus}
              value={filters.status}
              onValueChange={(v) => setStatus(asList(v))}
            >
              {({ value, onValueChange }) => (
                <FilterMulti
                  label={t.filterStatus}
                  badge={false}
                  options={labelled(BLOCK_STATUSES, statusLabel)}
                  value={asList(value)}
                  onValueChange={onValueChange}
                />
              )}
            </ToolbarFilter>
            {tenantOptions.length > 0 ? (
              <ToolbarFilter
                id="tenant"
                priority={2}
                label={o.filterTenant}
                value={filters.tenant}
                onValueChange={(v) => setList("tenant")(asList(v))}
              >
                {({ value, onValueChange }) => (
                  <FilterMulti
                    label={o.filterTenant}
                    badge={false}
                    options={tenantOptions}
                    value={asList(value)}
                    onValueChange={onValueChange}
                  />
                )}
              </ToolbarFilter>
            ) : null}
            <ToolbarFilter
              id="gate"
              priority={2}
              label={t.filterGate}
              value={filters.gate}
              onValueChange={(v) => setList("gate")(asList(v))}
            >
              {({ value, onValueChange }) => (
                <FilterMulti
                  label={t.filterGate}
                  badge={false}
                  options={labelled(BLOCK_GATES, gateLabel)}
                  value={asList(value)}
                  onValueChange={onValueChange}
                />
              )}
            </ToolbarFilter>
            <ToolbarFilter
              id="decision"
              priority={3}
              label={t.filterDecision}
              value={filters.decision}
              onValueChange={(v) => setList("decision")(asList(v))}
            >
              {({ value, onValueChange }) => (
                <FilterMulti
                  label={t.filterDecision}
                  badge={false}
                  options={labelled(BLOCK_DECISIONS, decisionLabel)}
                  value={asList(value)}
                  onValueChange={onValueChange}
                />
              )}
            </ToolbarFilter>
            <ToolbarFilter
              id="ecosystem"
              priority={4}
              label={t.filterEcosystem}
              value={filters.ecosystem}
              onValueChange={(v) => setList("ecosystem")(asList(v))}
            >
              {({ value, onValueChange }) => (
                <FilterMulti
                  label={t.filterEcosystem}
                  badge={false}
                  options={ecosystemOptions}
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
                onSelect: refresh,
              }}
            />
          </Toolbar>

          <h2 className="sr-only">{t.resultsHeading}</h2>
          <div ref={resultsRef} tabIndex={-1} className="min-w-0 outline-none">
            <Table
              variant="ledger"
              aria-label={t.tableLabel}
              columns={columns}
              rows={rows}
              getRowLabel={(e) =>
                t.rowLabel(
                  packageIdentity(e),
                  gateLabel(e.gate),
                  decisionLabel(e.decision),
                )
              }
              onRowActivate={(e) => onSearchChange({ entry: e.id })}
              {...(status === "error"
                ? {
                    status,
                    error: {
                      message: (
                        <>
                          <span className="block text-body-strong">
                            {t.errorTitle}
                          </span>
                          <span className="block">
                            {apiError(list.error).reason}
                          </span>
                        </>
                      ),
                      onRetry: () => void list.refetch(),
                    },
                  }
                : { status })}
              refreshing={refreshing}
              pageSize={pageSize}
              virtualize={false}
              empty={
                applied > 0
                  ? {
                      variant: "no-match",
                      title: t.noMatchTitle,
                      activeFilterCount: applied,
                      onClearFilters: clearAll,
                    }
                  : {
                      variant: "no-data",
                      title: t.emptyTitle,
                      description: t.emptyDescription,
                    }
              }
              footer={
                showPagination ? (
                  <Pagination
                    aria-label={t.rangeLabel}
                    cursor={search.after ?? null}
                    onCursorChange={(cursor) => {
                      if (cursor !== null && cursor === next?.cursor)
                        trail.advance(cursor);
                      onSearchChange({ after: cursor ?? undefined });
                    }}
                    previous={trail.previous}
                    next={next}
                    pageSize={pageSize}
                    onPageSizeChange={(size) => {
                      onPageSizeChange(size);
                      change({ limit: size });
                    }}
                    range={
                      trail.firstRow === undefined
                        ? undefined
                        : {
                            from: trail.firstRow,
                            to: trail.firstRow + rows.length - 1,
                          }
                    }
                    status={refreshing ? "loading" : "ready"}
                    resultsTarget={resultsRef}
                  />
                ) : undefined
              }
            />
          </div>

          {openEntry ? (
            <OrgEntryDrawer
              entry={openEntry}
              tenantName={tenantLabel(openEntry.tenant_id)}
              zone={iana}
              onClose={() => onSearchChange({ entry: undefined })}
            />
          ) : null}
        </>
      )}
    </div>
  );
}
