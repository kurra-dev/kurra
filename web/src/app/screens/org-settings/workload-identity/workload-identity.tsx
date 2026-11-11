import { useEffect, useMemo, useRef, type ReactNode } from "react";

import { Button } from "@/components/button";
import { resolveZone } from "@/components/datetime-picker";
import { EmptyState } from "@/components/empty-state";
import { InlineAlert } from "@/components/inline-alert";
import { Link } from "@/components/link";
import { Table } from "@/components/table";
import {
  Toolbar,
  ToolbarFilter,
  ToolbarSearch,
  type AppliedFilter,
} from "@/components/toolbar";
import { useAnnounce } from "@/hooks";

import { APIError } from "../../../lib/api";
import { useApiErrorCopy } from "../../../lib/api-error-copy";
import { useAuth, useTenantMe } from "../../../lib/auth";
import { useRegistries } from "../../../lib/queries/registries";
import { useOrgSettingsMap } from "../../../lib/queries/org-settings";
import {
  usePermissionCatalog,
  useTenantRoles,
} from "../../../lib/queries/roles";
import {
  usePrincipalChoices,
  useTrustPolicies,
  useWorkloadProviders,
} from "../../../lib/queries/workload-identity";
import type { TrustPolicy } from "../../../lib/types-workload-identity";
import { useTimeZonePreference } from "../../../lib/use-time-zone";
import { FilterMulti } from "../../activity/filters";
import { asList, useQueryText } from "../../registry-common/use-query-text";
import { useOrgSettingsMessages } from "../org-settings.messages";
import type { OrgSettingsSectionProps } from "../section-access";
import { policyColumns, type RowGates } from "./columns";
import { DeletePolicyDialog } from "./delete-dialog";
import { PolicyDrawer } from "./policy-drawer";
import { PolicyForm } from "./policy-form";
import {
  SP_WRITE,
  WI_WRITE,
  appliedFilterCount,
  editableHere,
  providerFilter,
  providerName,
  validateWorkloadIdentitySearch,
} from "./workload-identity-model";
import { useWorkloadIdentityMessages } from "./workload-identity.messages";
import { TTL_DEFAULT, readLimits } from "../limits/limits-model";

const ORG_SETTINGS_READ = "org_settings:read";

/** A length of time in seconds, in the words the section uses ("15 minutes"). */
function lifetimeWords(
  seconds: number,
  t: ReturnType<typeof useWorkloadIdentityMessages>,
) {
  return seconds % 60 === 0
    ? t.lifetimeMinutes(seconds / 60)
    : t.lifetimeSeconds(seconds);
}

/**
 * Organization > Settings > Workload identity: the trust policies that let a CI job trade its platform's identity token for a
 * short-lived kurra token. A ledger (search, provider and tenant filters, paged), an inspector for one policy with a test of
 * sample job details, an add and edit form in a drawer, and a typed delete. Overlays are search params of the page. A policy
 * belongs to the tenant the person is working in: changing one of another tenant needs a switch first, and a session with
 * no tenant sees only a note saying so.
 */
export function WorkloadIdentity(props: OrgSettingsSectionProps) {
  const { me } = useAuth();
  const t = useWorkloadIdentityMessages();
  if (!me.tenant) {
    return (
      <div data-slot="workload-identity" className="grid min-w-0 gap-2">
        <p className="m-0 text-small text-fg-muted">{t.intro}</p>
        <InlineAlert tone="info">{t.needsTenant}</InlineAlert>
      </div>
    );
  }
  return <WorkloadIdentityInTenant {...props} />;
}

function WorkloadIdentityInTenant({
  search: rawSearch,
  onSearchChange,
}: OrgSettingsSectionProps) {
  const t = useWorkloadIdentityMessages();
  const shell = useOrgSettingsMessages();
  const errorCopy = useApiErrorCopy();
  const announce = useAnnounce();
  const me = useTenantMe();
  const orgId = me.organization.id;
  const tenant = me.tenant;
  const has = (p: string) => me.permissions.includes(p);
  const canWrite = has(WI_WRITE);
  const canManage = canWrite && has(SP_WRITE);
  const [zone] = useTimeZonePreference();
  const iana = resolveZone(zone);
  const search = useMemo(
    () => validateWorkloadIdentitySearch(rawSearch),
    [rawSearch],
  );

  const providers = useWorkloadProviders(orgId, true);
  // What the form offers is read ahead, so Add opens with its choices instead of a loading drawer.
  usePrincipalChoices(tenant.id, canManage);
  usePermissionCatalog(canManage);
  useTenantRoles(tenant.id, canManage && has("roles:read"));
  const filter = useMemo(
    () => ({
      q: search.wiQ,
      providers: providerFilter(search),
      tenantId: search.wiTenant ? tenant.id : undefined,
    }),
    [search, tenant.id],
  );
  const list = useTrustPolicies(orgId, filter, true);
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
    onSearchChange({
      wiQ: undefined,
      wiProvider: undefined,
      wiTenant: undefined,
    });
  };

  // The overlays are search params: opening one clears the others, closing one rewrites the entry.
  const overlays = {
    wiPolicy: undefined,
    wiNew: undefined,
    wiEdit: undefined,
    wiDelete: undefined,
  };
  const onOpen = (id: string) => onSearchChange({ ...overlays, wiPolicy: id });
  const onAdd = () => onSearchChange({ ...overlays, wiNew: "add" });
  const onEdit = (id: string) => onSearchChange({ ...overlays, wiEdit: id });
  const onDelete = (id: string) =>
    onSearchChange({ wiNew: undefined, wiEdit: undefined, wiDelete: id });
  const onCloseOverlay = () => onSearchChange(overlays, { replace: true });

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

  const names = useRegistryNames(tenant.id, inspected?.tenant_id === tenant.id);
  const providerList = providers.data;
  const noProviders = providerList !== undefined && providerList.length === 0;

  const addUnavailable = !canWrite
    ? t.needsWrite
    : !has(SP_WRITE)
      ? t.needsPrincipals
      : noProviders
        ? t.noProvidersReason
        : undefined;

  const gatesFor = (row: TrustPolicy): RowGates => ({
    edit: !canWrite
      ? t.needsWrite
      : !editableHere(row, tenant.id)
        ? t.switchToEdit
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
        gates: gatesFor,
        onOpen: (row) => onOpen(row.id),
        onEdit: (row) => onEdit(row.id),
        onDelete: (row) => onDelete(row.id),
      }),
    // The callbacks close over render-scoped values that are in the deps.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [t, providerList, iana, canWrite, canManage, tenant.id, noProviders],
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
    ...(search.wiTenant
      ? [
          {
            id: "tenant",
            label: t.tenantChip(tenant.name),
            onRemove: () => onSearchChange({ wiTenant: undefined }),
          },
        ]
      : []),
  ];

  const firstUse =
    canWrite &&
    !addUnavailable &&
    status === "ready" &&
    rows.length === 0 &&
    applied === 0 &&
    list.isSuccess;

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
          ...(canWrite && !addUnavailable
            ? { action: { label: t.addAction, onSelect: onAdd } }
            : {}),
        };

  let body: ReactNode;
  if (licenseRefused) {
    body = (
      <EmptyState
        variant="locked"
        level={3}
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
        level={3}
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
          <ToolbarFilter
            id="tenant"
            priority={2}
            label={t.filterTenant}
            value={search.wiTenant ? ["current"] : []}
            onValueChange={(v) =>
              onSearchChange({
                wiTenant: asList(v).includes("current") ? "current" : undefined,
              })
            }
          >
            {({ value, onValueChange }) => (
              <FilterMulti
                badge={false}
                label={t.filterTenant}
                options={[
                  {
                    value: "current",
                    label: t.filterTenantOption(tenant.name),
                  },
                ]}
                value={asList(value)}
                onValueChange={onValueChange}
              />
            )}
          </ToolbarFilter>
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

        <h3 className="sr-only">{t.resultsHeading}</h3>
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

  const showForm = (search.wiNew !== undefined || editing) && providerList;
  return (
    <div data-slot="workload-identity" className="grid min-w-0 gap-4">
      <div className="flex min-w-0 flex-wrap items-start justify-between gap-x-6 gap-y-3">
        <div className="grid min-w-0 flex-1 gap-2 text-small text-fg-muted">
          <p className="m-0">{t.intro}</p>
          <p className="m-0">
            {t.lifetimeNote(lifetimeWords(ttl, t))}{" "}
            <Link href="#limits">{t.lifetimeLink}</Link>
          </p>
          <p className="m-0">{t.tenantNote(tenant.name)}</p>
        </div>
        {!forbidden && !licenseRefused ? (
          <Button
            // The first-run empty state carries its own primary Add: this one steps back to secondary.
            variant={firstUse ? "secondary" : "primary"}
            aria-haspopup="dialog"
            onClick={onAdd}
            {...(addUnavailable
              ? { unavailable: { reason: addUnavailable } }
              : {})}
          >
            {t.addAction}
          </Button>
        ) : null}
      </div>
      {noProviders && !forbidden && !licenseRefused ? (
        <InlineAlert tone="warning" title={t.noProvidersTitle}>
          {t.noProvidersDescription}
        </InlineAlert>
      ) : null}
      {body}

      {!forbidden && !licenseRefused && inspected && !showForm ? (
        <PolicyDrawer
          policy={inspected}
          orgId={orgId}
          orgName={me.organization.name}
          zone={iana}
          providers={providerList}
          registryNames={names}
          namesApply={inspected.tenant_id === tenant.id}
          gates={gatesFor(inspected)}
          onClose={onCloseOverlay}
          onEdit={() => onEdit(inspected.id)}
          onDelete={() => onDelete(inspected.id)}
        />
      ) : null}

      {!forbidden && !licenseRefused && canManage && showForm ? (
        <PolicyForm
          key={editing?.id ?? "new"}
          mode={editing ? "edit" : "new"}
          {...(editing ? { policy: editing } : {})}
          orgId={orgId}
          tenant={{ id: tenant.id, name: tenant.name }}
          held={me.permissions}
          providers={providerList}
          onClose={onCloseOverlay}
          onSaved={(saved) =>
            onSearchChange({ ...overlays, wiPolicy: saved.id })
          }
        />
      ) : null}

      {!forbidden && !licenseRefused && canWrite && deleting ? (
        <DeletePolicyDialog
          policy={deleting}
          orgId={orgId}
          orgName={me.organization.name}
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
