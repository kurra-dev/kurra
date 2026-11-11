import { useEffect, useMemo, useRef, type ReactNode } from "react";

import { Button } from "@/components/button";
import { resolveZone } from "@/components/datetime-picker";
import { EmptyState } from "@/components/empty-state";
import { InlineAlert } from "@/components/inline-alert";
import { Link } from "@/components/link";
import {
  PageHeader,
  PageHeaderActions,
  PageHeaderDescription,
  PageHeaderTitle,
} from "@/components/page-header";
import { Table } from "@/components/table";
import {
  Toolbar,
  ToolbarFilter,
  ToolbarSearch,
  type AppliedFilter,
} from "@/components/toolbar";
import { useAnnounce } from "@/hooks";

import { APIError } from "../../lib/api";
import { useApiErrorCopy } from "../../lib/api-error-copy";
import { useTenantMe } from "../../lib/auth";
import { APP_BASE } from "../../lib/paths";
import { useOrgSettingsMap } from "../../lib/queries/org-settings";
import { useRegistries } from "../../lib/queries/registries";
import { usePermissionCatalog, useTenantRoles } from "../../lib/queries/roles";
import {
  usePrincipalChoices,
  useTrustPolicies,
  useWorkloadProviders,
} from "../../lib/queries/workload-identity";
import type { TrustPolicy } from "../../lib/types-workload-identity";
import { useDocumentTitle } from "../../lib/use-document-title";
import { useTimeZonePreference } from "../../lib/use-time-zone";
import { FilterMulti } from "../activity/filters";
import { TTL_DEFAULT, readLimits } from "../org-settings/limits/limits-model";
import { useOrgSettingsMessages } from "../org-settings/org-settings.messages";
import { asList, useQueryText } from "../registry-common/use-query-text";
import { policyColumns, type RowGates } from "./columns";
import { DeletePolicyDialog } from "./delete-dialog";
import { PolicyDrawer } from "./policy-drawer";
import { PolicyForm } from "./policy-form";
import {
  SP_WRITE,
  WI_READ,
  WI_WRITE,
  appliedFilterCount,
  providerFilter,
  providerName,
  type WorkloadIdentitySearch,
} from "./workload-identity-model";
import {
  useWorkloadIdentityMessages,
  type WorkloadIdentityMessages,
} from "./workload-identity.messages";

/** Used for the route key and the title bar, which are not shown as page copy. */
export const WORKLOAD_IDENTITY_ROUTE_KEY = "access/workload-identity";

const ORG_SETTINGS_READ = "org_settings:read";
const LIMITS_HREF = `${APP_BASE}/organization/settings#limits`;

type SearchChange = (
  patch: Partial<Record<keyof WorkloadIdentitySearch, string | undefined>>,
  options?: { replace?: boolean },
) => void;

/** A length of time in seconds, in the words the page uses ("15 minutes"). */
function lifetimeWords(seconds: number, t: WorkloadIdentityMessages) {
  return seconds % 60 === 0
    ? t.lifetimeMinutes(seconds / 60)
    : t.lifetimeSeconds(seconds);
}

const OVERLAYS = {
  wiPolicy: undefined,
  wiNew: undefined,
  wiEdit: undefined,
  wiDelete: undefined,
};

/** Opening one overlay clears the others. */
const openOverlay = (patch: Partial<WorkloadIdentitySearch>) => ({
  ...OVERLAYS,
  ...patch,
});

export interface WorkloadIdentityPageProps {
  search: WorkloadIdentitySearch;
  onSearchChange: SearchChange;
}

/**
 * Access > Workload identity: the tenant's trust policies, which let a CI job trade its platform's identity token for a
 * short-lived kurra token of one of the tenant's service principals. A ledger (search and provider filter, paged), an
 * inspector for one policy with a test of sample job details, an add and edit form in a drawer, and a typed delete.
 * Overlays are search params. Plain props, not the router, so it tests without one. See ./README.md.
 */
export function WorkloadIdentityPage({
  search,
  onSearchChange,
}: WorkloadIdentityPageProps) {
  const t = useWorkloadIdentityMessages();
  const me = useTenantMe();
  useDocumentTitle(t.documentTitle(t.pageTitle));
  const has = (p: string) => me.permissions.includes(p);
  const canRead = has(WI_READ);
  const canWrite = has(WI_WRITE);
  const providers = useWorkloadProviders(me.tenant.id, canRead);
  const noProviders =
    providers.data !== undefined && providers.data.length === 0;
  const addUnavailable = !canWrite
    ? t.needsWrite
    : !has(SP_WRITE)
      ? t.needsPrincipals
      : noProviders
        ? t.noProvidersReason
        : undefined;
  const onAdd = () => onSearchChange(openOverlay({ wiNew: "add" }));
  // The same query as the ledger's, so this reads its cache.
  const list = useTrustPolicies(
    me.tenant.id,
    { q: search.wiQ, providers: providerFilter(search) },
    canRead,
  );
  // With nothing yet, the empty state's Add is the primary and the header's steps back (EMP-02).
  const firstUse =
    !addUnavailable &&
    appliedFilterCount(search) === 0 &&
    list.isSuccess &&
    (list.data.pages[0]?.data.length ?? 0) === 0;
  const addAction = {
    id: "add-policy",
    label: t.addAction,
    leading: undefined,
    onSelect: onAdd,
    ...(addUnavailable ? { unavailable: { reason: addUnavailable } } : {}),
  };

  return (
    <div data-slot="workload-identity" className="flex min-w-0 flex-col gap-4">
      <PageHeader variant="list" routeKey={WORKLOAD_IDENTITY_ROUTE_KEY}>
        <PageHeaderTitle>{t.pageTitle}</PageHeaderTitle>
        <PageHeaderDescription>{t.intro}</PageHeaderDescription>
        {canRead ? (
          firstUse ? (
            <PageHeaderActions secondary={[addAction]} />
          ) : (
            <PageHeaderActions primary={addAction} />
          )
        ) : null}
      </PageHeader>
      {canRead ? (
        <Ledger
          addUnavailable={addUnavailable}
          search={search}
          onSearchChange={onSearchChange}
          onAdd={onAdd}
        />
      ) : (
        <EmptyState
          variant="no-permission"
          level={2}
          title={t.forbiddenTitle}
          description={t.forbiddenDescription}
        />
      )}
    </div>
  );
}

function Ledger({
  addUnavailable,
  search,
  onSearchChange,
  onAdd,
}: {
  /** Why Add is unavailable, or nothing. */
  addUnavailable: string | undefined;
  search: WorkloadIdentitySearch;
  onSearchChange: SearchChange;
  onAdd: () => void;
}) {
  const t = useWorkloadIdentityMessages();
  const shell = useOrgSettingsMessages();
  const errorCopy = useApiErrorCopy();
  const announce = useAnnounce();
  const me = useTenantMe();
  const tenant = me.tenant;
  const orgId = me.organization.id;
  const has = (p: string) => me.permissions.includes(p);
  const canWrite = has(WI_WRITE);
  const canManage = canWrite && has(SP_WRITE);
  const [zone] = useTimeZonePreference();
  const iana = resolveZone(zone);

  const providers = useWorkloadProviders(tenant.id, true);
  // What the form offers is read ahead, so Add opens with its choices instead of a loading drawer.
  usePrincipalChoices(tenant.id, canManage);
  usePermissionCatalog(canManage);
  useTenantRoles(tenant.id, canManage && has("roles:read"));
  const filter = useMemo(
    () => ({ q: search.wiQ, providers: providerFilter(search) }),
    [search],
  );
  const list = useTrustPolicies(tenant.id, filter, true);
  const settings = useOrgSettingsMap(orgId, has(ORG_SETTINGS_READ));
  const ttl =
    (settings.data ? readLimits(settings.data).ttlSeconds : null) ??
    TTL_DEFAULT;

  const rows = useMemo(
    () => list.data?.pages.flatMap((p) => p.data) ?? [],
    [list.data],
  );
  const total = list.data?.pages[0]?.meta.total ?? 0;
  const applied = appliedFilterCount(search);

  const error = list.error;
  const licenseRefused =
    error instanceof APIError &&
    error.status === 403 &&
    /not licensed/i.test(error.message);
  const forbidden =
    error instanceof APIError && error.status === 403 && !licenseRefused;
  const status =
    list.isError && !forbidden && !licenseRefused
      ? "error"
      : list.isPending && !forbidden && !licenseRefused
        ? "loading"
        : "ready";

  const [text, setText] = useQueryText(search.wiQ, (q) =>
    onSearchChange({ wiQ: q }, { replace: true }),
  );
  const clearAll = () => {
    setText("");
    onSearchChange({ wiQ: undefined, wiProvider: undefined });
  };

  const onOpen = (id: string) => onSearchChange(openOverlay({ wiPolicy: id }));
  const onEdit = (id: string) => onSearchChange(openOverlay({ wiEdit: id }));
  const onDelete = (id: string) =>
    onSearchChange({ wiNew: undefined, wiEdit: undefined, wiDelete: id });
  const onCloseOverlay = () => onSearchChange(OVERLAYS, { replace: true });

  const find = (id: string | undefined): TrustPolicy | undefined =>
    id ? rows.find((r) => r.id === id) : undefined;
  const inspected = find(search.wiPolicy);
  const editing = find(search.wiEdit);
  const deleting = find(search.wiDelete);
  const wanted = search.wiPolicy ?? search.wiEdit ?? search.wiDelete;
  const missing =
    wanted !== undefined &&
    list.isSuccess &&
    !list.isFetching &&
    !list.hasNextPage &&
    !find(wanted);

  const names = useRegistryNames(tenant.id, inspected !== undefined);
  const providerList = providers.data;
  const noProviders = providerList !== undefined && providerList.length === 0;

  const gates = (): RowGates => ({
    edit: !canWrite
      ? t.needsWrite
      : !has(SP_WRITE)
        ? t.needsPrincipals
        : noProviders
          ? t.noProvidersReason
          : undefined,
    delete: !canWrite ? t.needsWrite : undefined,
  });

  const lastCount = useRef<string | null>(null);
  useEffect(() => {
    if (status !== "ready" || forbidden || licenseRefused) return;
    const key = `${total}:${applied}`;
    if (lastCount.current !== null && lastCount.current !== key)
      announce(t.resultAnnouncement(total), {
        politeness: "polite",
        key: "workload-identity:count",
      });
    lastCount.current = key;
  }, [status, forbidden, licenseRefused, total, applied, announce, t]);

  const columns = useMemo(
    () =>
      policyColumns({
        messages: t,
        providers: providerList,
        zone: iana,
        gates,
        onOpen: (row) => onOpen(row.id),
        onEdit: (row) => onEdit(row.id),
        onDelete: (row) => onDelete(row.id),
      }),
    // The callbacks close over render-scoped values that are in the deps.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [t, providerList, iana, canWrite, canManage, noProviders],
  );

  const chips: AppliedFilter[] = [
    ...(search.wiQ?.trim()
      ? [
          {
            id: "q",
            label: t.searchChip(search.wiQ.trim()),
            onRemove: () => {
              setText("");
              onSearchChange({ wiQ: undefined });
            },
          },
        ]
      : []),
    ...(providerFilter(search).length > 0
      ? [
          {
            id: "provider",
            label: t.providerChip(
              providerFilter(search)
                .map((id) => providerName(providerList, id))
                .join(", "),
            ),
            onRemove: () => onSearchChange({ wiProvider: undefined }),
          },
        ]
      : []),
  ];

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
          description: canWrite ? t.emptyDescription : t.emptyReadOnly,
          // The first-use primary; the header's Add policy steps back to secondary meanwhile.
          ...(addUnavailable
            ? {}
            : { action: { label: t.addAction, onSelect: onAdd } }),
        };

  let body: ReactNode;
  if (licenseRefused) {
    body = (
      <EmptyState
        variant="locked"
        level={2}
        feature={t.featureName}
        licenseNeed={shell.lockedLicense}
        title={shell.lockedTitle(t.featureName)}
        description={shell.lockedDescription(t.featureName)}
        action={{
          label: shell.lockedAction,
          href: `mailto:sales@kurra.dev?subject=${encodeURIComponent(shell.lockedMailSubject(t.featureName))}`,
        }}
      />
    );
  } else if (forbidden) {
    body = (
      <EmptyState
        variant="no-permission"
        level={2}
        title={t.forbiddenTitle}
        description={t.forbiddenDescription}
      />
    );
  } else {
    body = (
      <>
        <Toolbar
          aria-label={t.filtersLabel}
          density="compact"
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
          {providerList && providerList.length > 0 ? (
            <ToolbarFilter
              id="provider"
              priority={3}
              label={t.filterProvider}
              value={providerFilter(search)}
              onValueChange={(v) =>
                onSearchChange({
                  wiProvider:
                    asList(v).length > 0 ? asList(v).join(",") : undefined,
                })
              }
            >
              {({ value, onValueChange }) => (
                <FilterMulti
                  label={t.filterProvider}
                  options={providerList.map((p) => ({
                    value: p.id,
                    label: p.display_name,
                  }))}
                  value={asList(value)}
                  onValueChange={onValueChange}
                />
              )}
            </ToolbarFilter>
          ) : null}
        </Toolbar>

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
          rows={rows}
          clientSort
          getRowLabel={(row) =>
            t.rowLabel(row.repository, providerName(providerList, row.provider))
          }
          onRowActivate={(row) => onOpen(row.id)}
          {...(status === "error"
            ? {
                status: "error" as const,
                error: {
                  message: (
                    <>
                      <b>{t.loadErrorTitle}</b> {errorCopy(error).reason}
                    </>
                  ),
                  onRetry: () => void list.refetch(),
                },
              }
            : { status })}
          refreshing={list.isFetching && !list.isPending}
          scroll="self"
          className="max-h-[32rem] isolate"
          empty={empty}
          footer={
            list.hasNextPage ? (
              <div className="flex justify-center p-3">
                <Button
                  loading={list.isFetchingNextPage}
                  onClick={() => void list.fetchNextPage()}
                >
                  {t.loadMore}
                </Button>
              </div>
            ) : undefined
          }
        />
      </>
    );
  }

  const blocked = forbidden || licenseRefused;
  const showForm =
    canManage && (search.wiNew !== undefined || editing) && providerList;
  return (
    <div data-slot="workload-identity-ledger" className="grid min-w-0 gap-4">
      <div className="grid min-w-0 gap-2 text-small text-fg-muted">
        <p className="m-0">{t.tenantNote(tenant.name)}</p>
        {has(ORG_SETTINGS_READ) ? (
          <p className="m-0">
            {t.lifetimeNote(lifetimeWords(ttl, t))}{" "}
            <Link href={LIMITS_HREF}>{t.lifetimeLink}</Link>
          </p>
        ) : null}
      </div>
      {noProviders && !blocked ? (
        <InlineAlert tone="warning" title={t.noProvidersTitle}>
          {t.noProvidersDescription}
        </InlineAlert>
      ) : null}
      {body}

      {!blocked && inspected && !showForm ? (
        <PolicyDrawer
          policy={inspected}
          tenant={tenant}
          orgId={orgId}
          zone={iana}
          providers={providerList}
          registryNames={names}
          gates={gates()}
          onClose={onCloseOverlay}
          onEdit={() => onEdit(inspected.id)}
          onDelete={() => onDelete(inspected.id)}
        />
      ) : null}

      {!blocked && showForm ? (
        <PolicyForm
          key={editing?.id ?? "new"}
          mode={editing ? "edit" : "new"}
          {...(editing ? { policy: editing } : {})}
          tenant={tenant}
          held={me.permissions}
          providers={providerList}
          onClose={onCloseOverlay}
          onSaved={(saved) =>
            onSearchChange(openOverlay({ wiPolicy: saved.id }))
          }
        />
      ) : null}

      {!blocked && canWrite && deleting ? (
        <DeletePolicyDialog
          policy={deleting}
          tenant={tenant}
          lifetime={lifetimeWords(ttl, t)}
          onClose={() =>
            onSearchChange({ wiDelete: undefined }, { replace: true })
          }
          onDone={() => {
            if (search.wiPolicy === deleting.id) onCloseOverlay();
            else onSearchChange({ wiDelete: undefined }, { replace: true });
          }}
        />
      ) : null}
    </div>
  );
}

/** Registry names by id for the tenant's active mirrors and hosted registries (the inspector names what a token reaches). */
function useRegistryNames(tenantId: string, enabled: boolean) {
  const mirrors = useRegistries(tenantId, "mirror", ["active"], enabled);
  const hosted = useRegistries(tenantId, "hosted", ["active"], enabled);
  return useMemo(
    () =>
      new Map(
        [...mirrors.rows, ...hosted.rows].map((r) => [r.id, r.display_name]),
      ),
    [mirrors.rows, hosted.rows],
  );
}
