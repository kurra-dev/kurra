import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { Trans } from "@lingui/react/macro";

import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
import type { NavigationBlocker } from "@/components/create-edit-form";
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
import { StickyScope } from "@/components/sticky-regions";
import { Table, type TableSort } from "@/components/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/tabs";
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
import { TenantName } from "../../lib/tenant-name";
import {
  usePublicBaseUrl,
  useRegistries,
  useRestoreRegistry,
} from "../../lib/queries/registries";
import { useHostedCount } from "../../lib/queries/packages";
import { useEntitlements } from "../../lib/queries/shell";
import { storageStateOf, useTenantBucket } from "../../lib/queries/storage";
import {
  REGISTRY_STATES,
  type Registry,
  type RegistryState,
} from "../../lib/types-registries";
import { useDocumentTitle } from "../../lib/use-document-title";
import { useTimeZonePreference } from "../../lib/use-time-zone";
import { chosenLabel, type FilterOption } from "../activity/filter-options";
import { FilterMulti } from "../activity/filters";
import { ecosystemName } from "../package-detail/ecosystem";
import { copyFor, useCreateMessages } from "../registry-common/create-copy";
import { CreateRegistryForm } from "../registry-common/create-form";
import { useEditMessages } from "../registry-common/edit-copy";
import { EditRegistryForm } from "../registry-common/edit-form";
import { CREATE_FIELD_COUNT, usesPage } from "../registry-common/form-fields";
import {
  PurgeRegistryDialog,
  RemoveRegistryDialog,
} from "../registry-common/lifecycle-dialogs";
import { useRegistryCommonMessages } from "../registry-common/registry-common.messages";
import { StorageBanner } from "../registry-common/storage-banner";
import { HostedEditSections } from "./hosted-edit-sections";
import {
  PERM,
  clientUrl,
  registryQuota,
} from "../registry-common/registry-model";
import { asList, useQueryText } from "../registry-common/use-query-text";
import { hostedColumns } from "./columns";
import { EverHostedTab } from "./ever-hosted";
import { HostedDrawer } from "./hosted-drawer";
import {
  applyFilters,
  appliedFilterCount,
  effectiveSort,
  sortRows,
} from "./hosted-model";
import {
  joinList,
  splitList,
  statesOf,
  type HostedSearch,
  type SortKey,
} from "./hosted-state";
import { useHostedMessages } from "./hosted.messages";

export interface HostedProps {
  /** The URL's params: tab, search, filters, sort, the open registry, the edit and Create dialogs. */
  search: HostedSearch;
  /** Merge these into the URL (a key set to undefined is removed). `replace` rewrites the entry instead of pushing. */
  onSearchChange: (
    patch: Partial<HostedSearch>,
    options?: { replace?: boolean },
  ) => void;
  /** Where the tenant's object storage is set up. */
  storageHref: string;
  /** The router's blocker for the Edit page's unsaved-changes guard. */
  navigationBlocker?: NavigationBlocker;
}

/**
 * Registry > Hosted: the registries this tenant publishes to (kurra is the origin) and the ever-hosted names its mirrors
 * refuse to serve. Two sections as tabs so only one self-scrolling ledger is on screen. Creating needs registries:admin. Add
 * is a dialog; Edit is a dialog, or a page that replaces the list when the registry has six or more controls (CEF-01). See
 * ./README.md.
 */
export function Hosted({
  search,
  onSearchChange,
  storageHref,
  navigationBlocker,
}: HostedProps) {
  const common = useRegistryCommonMessages();
  const createCopy = copyFor(useCreateMessages(), "hosted");
  const editCopy = useEditMessages();
  const t = useHostedMessages();
  const apiError = useApiErrorCopy();
  const { me } = useAuth();
  const tenant = me.tenant.name;
  const toast = useToast();
  const announce = useAnnounce();
  const has = (p: string) => me.permissions.includes(p);
  const canRead = has(PERM.read);
  const canAdmin = has(PERM.admin);
  const canHardDelete = has(PERM.hardDelete);
  const tenantId = me.tenant.id;
  const [zone] = useTimeZonePreference();
  const iana = resolveZone(zone);
  const origin = usePublicBaseUrl();

  const states = statesOf(search.state);
  const data = useRegistries(
    tenantId,
    "hosted",
    search.tab === "names" ? ["active"] : states,
    canRead,
  );
  const bucket = useTenantBucket(tenantId, has("bucket:read"));
  const restore = useRestoreRegistry(tenantId);
  const plan = useEntitlements(me.organization.id).data;
  const limit = plan?.max_hosted_registries;
  const canAccess = has(PERM.access);
  const licensedClientIp = plan?.advanced_rbac === true;
  const used = useHostedCount(tenantId, canRead).data;
  const quota = registryQuota(used, limit);
  const atLimitReason = quota?.full ? t.atLimit(quota.max) : undefined;
  const [removing, setRemoving] = useState<Registry | null>(null);
  const [purging, setPurging] = useState<Registry | null>(null);
  const justCreated = useRef(false);
  // "Now" for the days-left text: refreshed whenever the rows are (the reference changes with each fetch).
  // eslint-disable-next-line react-hooks/exhaustive-deps
  const now = useMemo(() => new Date(), [data.rows]);
  const bucketName = bucket.data?.bucket;
  const noBucket = storageStateOf(bucket) === "none";

  const stateOptions: FilterOption[] = useMemo(
    () =>
      REGISTRY_STATES.map((value) => ({
        value,
        label: t.stateOptions[value],
      })),
    [t.stateOptions],
  );

  const tab = search.tab === "names" ? "names" : "registries";
  const selectedId = search.registry;
  const creating = search.new !== undefined;
  const onTab = (next: string) =>
    onSearchChange({
      tab: next === "names" ? "names" : undefined,
      q: undefined,
      eco: undefined,
      state: undefined,
      sort: undefined,
      dir: undefined,
      registry: undefined,
      key: undefined,
      edit: undefined,
      new: undefined,
    });
  const onOpen = (id: string) =>
    onSearchChange({
      registry: id,
      key: undefined,
      new: undefined,
      edit: undefined,
    });
  const onAdd = () =>
    onSearchChange({
      new: "npm",
      registry: undefined,
      key: undefined,
      edit: undefined,
    });
  const onCloseOverlay = () =>
    onSearchChange(
      { registry: undefined, key: undefined, new: undefined, edit: undefined },
      { replace: true },
    );
  const onEdit = (r: Registry) => onSearchChange({ edit: r.id });
  // Closing the Edit page also lets go of the signing key it was opened to mark.
  const onCloseEdit = () =>
    onSearchChange({ edit: undefined, key: undefined }, { replace: true });

  const forbidden = !canRead || data.forbidden;

  const sort = effectiveSort(search);
  const filtered = useMemo(
    () =>
      sortRows(applyFilters(data.rows, search), sort.key, sort.direction, now),
    [data.rows, search, sort.key, sort.direction, now],
  );
  const applied = appliedFilterCount(search);
  const eco = splitList(search.eco);

  const ecosystemOptions: FilterOption[] = useMemo(() => {
    const present = new Set(data.rows.map((r) => r.ecosystem));
    for (const v of splitList(search.eco)) present.add(v);
    return [...present]
      .map((value) => ({ value, label: ecosystemName(value) }))
      .sort((a, b) => a.label.localeCompare(b.label));
  }, [data.rows, search.eco]);

  const [text, setText] = useQueryText(
    tab === "registries" ? search.q : undefined,
    (q) => onSearchChange({ q }, { replace: true }),
  );
  const change = (patch: Partial<HostedSearch>) => onSearchChange(patch);
  const clearAll = () => {
    setText("");
    change({ q: undefined, eco: undefined, state: undefined });
  };
  const nonDefaultStates = !(states.length === 1 && states[0] === "active");

  const chips: AppliedFilter[] = [
    ...eco.map((v) => ({
      id: `eco:${v}`,
      label: t.chip(t.filterEcosystem, chosenLabel(ecosystemOptions, v, "")),
      onRemove: () => change({ eco: joinList(eco.filter((x) => x !== v)) }),
    })),
    ...(nonDefaultStates
      ? states.map((v) => ({
        id: `state:${v}`,
        label: t.chip(t.filterState, t.stateOptions[v]),
        onRemove: () =>
          change({ state: joinList(states.filter((x) => x !== v)) }),
      }))
      : []),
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

  const status = forbidden
    ? "ready"
    : data.allFailed
      ? "error"
      : data.isPending
        ? "loading"
        : "ready";

  const lastCount = useRef<string | null>(null);
  useEffect(() => {
    if (status !== "ready" || tab !== "registries") return;
    const key = `${filtered.length}:${applied}`;
    if (lastCount.current !== null && lastCount.current !== key)
      announce(t.resultAnnouncement(filtered.length), {
        politeness: "polite",
        key: "hosted:count",
      });
    lastCount.current = key;
  }, [status, tab, filtered.length, applied, announce, t]);

  const copyAddress = async (row: Registry) => {
    try {
      await navigator.clipboard.writeText(clientUrl(row, origin));
      toast.success(t.copiedAddress);
    } catch {
      toast.error(t.copyFailed);
    }
  };

  const doRestore = async (row: Registry) => {
    if (quota?.full) return;
    try {
      await restore.mutateAsync(row.id);
      toast.success(common.restored(row.display_name));
    } catch (error) {
      toast.error(
        common.restoreFailed(
          row.display_name,
          error instanceof APIError && error.status === 409
            ? common.restoreExpired
            : apiError(error).reason,
        ),
      );
    }
  };

  const columns = useMemo(
    () =>
      hostedColumns({
        messages: t,
        zone: iana,
        now,
        origin,
        canAdmin,
        canHardDelete,
        atLimitReason,
        onOpen: (r) => onOpen(r.id),
        onEdit,
        onRemove: setRemoving,
        onRestore: (r) => void doRestore(r),
        onPurge: setPurging,
        onCopyAddress: (r) => void copyAddress(r),
      }),
    // The callbacks are stable enough for a render-scoped memo; the data they close over is in the deps.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [t, iana, now, origin, canAdmin, canHardDelete, atLimitReason],
  );

  const selected = selectedId
    ? data.rows.find((r) => r.id === selectedId)
    : undefined;
  const editing = search.edit
    ? data.rows.find((r) => r.id === search.edit && r.state === "active")
    : undefined;
  // Six or more controls make a form a page that replaces the list (CEF-01): Add always has six, and Edit is always a page.
  const createPage =
    !forbidden && canAdmin && creating && usesPage(CREATE_FIELD_COUNT);
  const editPage = !forbidden && canAdmin && !!editing;
  const formHeading = createPage
    ? createCopy.title
    : editPage && editing
      ? editCopy.title(editing.display_name)
      : undefined;

  // Before the header's own effect checks the title.
  const documentTitle = formHeading
    ? common.formDocumentTitle(formHeading)
    : t.documentTitle;
  useDocumentTitle(documentTitle);

  const settled = !data.isPending && !data.isFetching;
  const missing =
    selectedId !== undefined &&
    !selected &&
    settled &&
    data.failed.length === 0;

  const canCreate = canAdmin && !quota?.full;
  // Permission wins over the limit.
  const createGate = !canAdmin
    ? { unavailable: { reason: t.needsAdmin } }
    : atLimitReason
      ? { unavailable: { reason: atLimitReason } }
      : {};
  const addAction = {
    id: "create-hosted",
    label: t.addAction,
    onSelect: onAdd,
    ...createGate,
  };
  const firstUse =
    canCreate && status === "ready" && data.rows.length === 0 && applied === 0;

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
        ...(canCreate
          ? { action: { label: t.addAction, onSelect: onAdd } }
          : {}),
      };

  const registriesTab: ReactNode = (
    <div className="flex min-w-0 flex-col gap-4">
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
          id="ecosystem"
          priority={1}
          label={t.filterEcosystem}
          value={eco}
          onValueChange={(v) => change({ eco: joinList(asList(v)) })}
        >
          {({ value, onValueChange }) => (
            <FilterMulti
              badge={false}
              label={t.filterEcosystem}
              options={ecosystemOptions}
              value={asList(value)}
              onValueChange={onValueChange}
            />
          )}
        </ToolbarFilter>
        <ToolbarFilter
          id="state"
          priority={2}
          label={t.filterState}
          value={states}
          onValueChange={(v) => {
            const joined = joinList(asList(v) as RegistryState[]);
            change({ state: joined === "active" ? undefined : joined });
          }}
        >
          {({ value, onValueChange }) => (
            <FilterMulti
              badge={false}
              label={t.filterState}
              options={stateOptions}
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
            onSelect: () => data.refetchAll(),
          }}
        />
      </Toolbar>

      {data.failed.length > 0 && !data.allFailed ? (
        <InlineAlert tone="warning" insertion="dynamic">
          <span>
            {t.partialError(data.failed.map((f) => t.stateOptions[f.state]))}
          </span>{" "}
          <Button onClick={data.refetch}>{t.retry}</Button>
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
        getRowLabel={(r) =>
          t.rowLabel(r.display_name, ecosystemName(r.ecosystem))
        }
        onRowActivate={(r) => onOpen(r.id)}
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
              message: t.loadError(apiError(data.failed[0]?.error).reason),
              onRetry: data.refetch,
            },
          }
          : { status })}
        refreshing={data.isFetching && !data.isPending}
        scroll="self"
        className={`${LEDGER_MAX_H} isolate`}
        empty={empty}
      />
    </div>
  );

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
        {noBucket ? (
          <StorageBanner canWrite={has("bucket:write")} href={storageHref} />
        ) : (
          <p className="m-0 max-w-prose text-small text-fg-muted">
            {bucketName ? t.storageDescription(bucketName) : t.storageUnknown}
          </p>
        )}
        <Tabs variant="panel" value={tab} onValueChange={onTab}>
          <TabsList aria-label={t.tabsLabel}>
            <TabsTrigger value="registries">{t.tabRegistries}</TabsTrigger>
            <TabsTrigger
              value="names"
              {...(canAdmin ? {} : { unavailable: { reason: t.needsAdmin } })}
            >
              {t.tabNames}
            </TabsTrigger>
          </TabsList>
          <TabsContent value="registries">{registriesTab}</TabsContent>
          <TabsContent value="names">
            <EverHostedTab
              search={search}
              onSearchChange={onSearchChange}
              tenantId={tenantId}
              tenantName={me.tenant.name}
              zone={iana}
              canAdmin={canAdmin}
              registries={data.rows}
            />
          </TabsContent>
        </Tabs>
      </>
    );
  }

  const createForm =
    !forbidden && canAdmin ? (
      <CreateRegistryForm
        kind="hosted"
        open={creating}
        onOpenChange={(open) => {
          if (open) return;
          // A successful create has already moved to the new registry's drawer: closing must not undo that.
          if (justCreated.current) justCreated.current = false;
          else onCloseOverlay();
        }}
        choice={search.new}
        onChoiceChange={(id) => onSearchChange({ new: id }, { replace: true })}
        tenantId={tenantId}
        tenantName={me.tenant.name}
        storageHref={storageHref}
        navigationBlocker={navigationBlocker}
        onCreated={(created) => {
          justCreated.current = true;
          onSearchChange({ registry: created.id, new: undefined });
        }}
      />
    ) : null;

  const editForm =
    !forbidden && canAdmin && editing ? (
      <EditRegistryForm
        registry={editing}
        tenantId={tenantId}
        tenantName={me.tenant.name}
        storageHref={storageHref}
        navigationBlocker={navigationBlocker}
        onClose={onCloseEdit}
        onSaved={onCloseEdit}
      />
    ) : null;

  if (formHeading)
    return (
      <div data-slot="hosted" className="flex min-w-0 flex-col gap-4">
        <PageHeader variant="object" routeKey={t.routeKey}>
          <PageHeaderTitle>{formHeading}</PageHeaderTitle>
          <PageHeaderDescription>
            {createPage ? createCopy.description : editCopy.description}
          </PageHeaderDescription>
        </PageHeader>
        <StickyScope>
          <div className="flex min-w-0 flex-col gap-8">
            {createPage ? createForm : editForm}
            {/* Changes to the names and keys are made on the spot, so they sit below the form and are not saved with it. */}
            {editPage && editing ? (
              <HostedEditSections
                registry={editing}
                tenantId={tenantId}
                tenantName={me.tenant.name}
                canAdmin={canAdmin}
                canAccess={canAccess}
                licensedClientIp={licensedClientIp}
                focusKey={search.key}
              />
            ) : null}
          </div>
        </StickyScope>
      </div>
    );

  return (
    <div data-slot="hosted" className="flex min-w-0 flex-col gap-4">
      <PageHeader variant="list" routeKey={t.routeKey}>
        <PageHeaderTitle>{t.pageTitle}</PageHeaderTitle>
        {quota && !forbidden ? (
          <PageHeaderBadges
            chips={[
              <Chip key="hosted" title={t.hostedChipNote}>
                {t.hostedChip(quota.used, quota.max)}
              </Chip>,
            ]}
          />
        ) : null}
        <PageHeaderDescription>
          <Trans
            id="hosted.description"
            comment="Page description. The placeholder is a tenant name, shown emphasized. A tenant is a team or business unit with its own registries."
          >
            Hosted registries are registries Kurra owns. Teams in the{" "}
            <TenantName>{tenant}</TenantName> tenant publish packages to them,
            and Kurra stores and serves the packages.
          </Trans>
        </PageHeaderDescription>
        {!forbidden ? (
          // The first-use empty state carries its own primary Create: the header's steps back to secondary.
          <PageHeaderActions
            {...(firstUse
              ? { secondary: [addAction] }
              : { primary: addAction })}
          />
        ) : null}
      </PageHeader>
      {body}

      {createForm}
      {editForm}

      {!forbidden && selected && !creating && tab === "registries" ? (
        <HostedDrawer
          registry={selected}
          tenantId={tenantId}
          tenantName={me.tenant.name}
          zone={iana}
          now={now}
          origin={origin}
          bucket={bucketName}
          canAdmin={canAdmin}
          canHardDelete={canHardDelete}
          canAccess={canAccess}
          licensedClientIp={licensedClientIp}
          atLimitReason={atLimitReason}
          onClose={onCloseOverlay}
          onEdit={() => onEdit(selected)}
          onRemove={() => setRemoving(selected)}
          onRestore={() => void doRestore(selected)}
          onPurge={() => setPurging(selected)}
        />
      ) : null}

      {removing ? (
        <RemoveRegistryDialog
          registry={removing}
          noun="hosted registry"
          tenantId={tenantId}
          tenantName={me.tenant.name}
          origin={origin}
          onClose={() => setRemoving(null)}
          onDone={() => setRemoving(null)}
        />
      ) : null}
      {purging ? (
        <PurgeRegistryDialog
          registry={purging}
          noun="hosted registry"
          tenantId={tenantId}
          tenantName={me.tenant.name}
          origin={origin}
          onClose={() => setPurging(null)}
          onDone={() => setPurging(null)}
        />
      ) : null}
    </div>
  );
}
