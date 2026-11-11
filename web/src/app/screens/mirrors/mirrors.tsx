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
import { useTenantMe } from "../../lib/auth";
import { TenantName } from "../../lib/tenant-name";
import { useMirrorCount } from "../../lib/queries/packages";
import { useEntitlements } from "../../lib/queries/shell";
import { storageStateOf, useTenantBucket } from "../../lib/queries/storage";
import {
  useDiscovery,
  usePublicBaseUrl,
  useRegistries,
  useRestoreRegistry,
  useUpstreamCredentials,
} from "../../lib/queries/registries";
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
  PurgeCacheDialog,
  PurgeRegistryDialog,
  RemoveRegistryDialog,
} from "../registry-common/lifecycle-dialogs";
import { StorageBanner } from "../registry-common/storage-banner";
import {
  PERM,
  clientUrl,
  credentialsById,
  registryQuota,
} from "../registry-common/registry-model";
import { useRegistryCommonMessages } from "../registry-common/registry-common.messages";
import { asList, useQueryText } from "../registry-common/use-query-text";
import { mirrorColumns } from "./columns";
import { MirrorDrawer } from "./mirror-drawer";
import {
  applyFilters,
  appliedFilterCount,
  effectiveSort,
  sortRows,
} from "./mirrors-model";
import {
  joinList,
  splitList,
  statesOf,
  type MirrorsSearch,
  type SortKey,
} from "./mirrors-state";
import { MirrorEditSections } from "./mirror-edit-sections";
import { MIRRORS_ROUTE_KEY, useMirrorsMessages } from "./mirrors.messages";

export interface MirrorsProps {
  /** The URL's params: search, filters, sort, the open mirror, the edit and Add dialogs. */
  search: MirrorsSearch;
  /** Merge these into the URL (a key set to undefined is removed). `replace` rewrites the entry instead of pushing. */
  onSearchChange: (
    patch: Partial<MirrorsSearch>,
    options?: { replace?: boolean },
  ) => void;
  /** Where Credentials and organization settings live; settings is absent while that page is not built. */
  credentialsHref: string;
  settingsHref: string | undefined;
  /** Where the tenant's object storage is set up. */
  storageHref: string;
  /** The router's blocker for the Add and Edit pages' unsaved-changes guard. */
  navigationBlocker?: NavigationBlocker;
}

/**
 * Registry > Mirrors: every upstream registry this tenant pulls through and caches (any ecosystem) as one ledger, with the
 * credential each uses. A row opens in an inspector drawer; Add and Edit are a dialog or, with six or more controls, a page
 * that replaces the list (CEF-01); Remove is a soft delete with a restore window. Plain props, not the router, so it tests
 * without one. See ./README.md.
 */
export function Mirrors({
  search,
  onSearchChange,
  credentialsHref,
  settingsHref,
  storageHref,
  navigationBlocker,
}: MirrorsProps) {
  const t = useMirrorsMessages();
  const common = useRegistryCommonMessages();
  const createCopy = copyFor(useCreateMessages(), "mirror");
  const editCopy = useEditMessages();
  const describe = useApiErrorCopy();
  const me = useTenantMe();
  const toast = useToast();
  const announce = useAnnounce();
  const stateOptions: FilterOption[] = useMemo(
    () =>
      REGISTRY_STATES.map((value) => ({
        value,
        label: t.stateOptions[value],
      })),
    [t],
  );
  const has = (p: string) => me.permissions.includes(p);
  const canRead = has(PERM.read);
  const canAdmin = has(PERM.admin);
  const canHardDelete = has(PERM.hardDelete);
  const canSeeCredentials = has(PERM.credentials);
  const canAccess = has(PERM.access);
  const tenantId = me.tenant.id;
  const [zone] = useTimeZonePreference();
  const iana = resolveZone(zone);
  const origin = usePublicBaseUrl();
  const homebrewMetadata = useDiscovery().data?.homebrew_metadata;

  const states = statesOf(search.state);
  const data = useRegistries(tenantId, "mirror", states, canRead);
  const creds = useUpstreamCredentials(tenantId, canRead && canSeeCredentials);
  const entitlements = useEntitlements(me.organization.id);
  const used = useMirrorCount(tenantId, canRead).data;
  const quota = registryQuota(used, entitlements.data?.max_mirrors);
  const atLimitReason = quota?.full ? t.atLimit(quota.max) : undefined;
  const bucket = useTenantBucket(tenantId, has("bucket:read"));
  const noStorage = storageStateOf(bucket) === "none";
  const restore = useRestoreRegistry(tenantId);
  const [removing, setRemoving] = useState<Registry | null>(null);
  const [purging, setPurging] = useState<Registry | null>(null);
  const [purgingCache, setPurgingCache] = useState<Registry | null>(null);
  const justCreated = useRef(false);
  // "Now" for the days-left text: refreshed whenever the rows are (the reference changes with each fetch).
  // eslint-disable-next-line react-hooks/exhaustive-deps
  const now = useMemo(() => new Date(), [data.rows]);

  const selectedId = search.mirror;
  const creating = search.new !== undefined;
  const onOpen = (id: string) =>
    onSearchChange({
      mirror: id,
      key: undefined,
      new: undefined,
      edit: undefined,
    });
  const onAdd = () =>
    onSearchChange({
      new: "npm",
      mirror: undefined,
      key: undefined,
      edit: undefined,
    });
  const onCloseOverlay = () =>
    onSearchChange(
      { mirror: undefined, new: undefined, edit: undefined },
      { replace: true },
    );
  const onEdit = (r: Registry) => onSearchChange({ edit: r.id });
  const onCloseEdit = () =>
    onSearchChange({ edit: undefined, key: undefined }, { replace: true });

  const forbidden = !canRead || data.forbidden;
  const credentialsKnown = canSeeCredentials && creds.isSuccess;
  const credentialMap = useMemo(
    () => (credentialsKnown ? credentialsById(creds.data) : undefined),
    [credentialsKnown, creds.data],
  );

  const sort = effectiveSort(search);
  const filtered = useMemo(
    () =>
      sortRows(
        applyFilters(data.rows, search),
        sort.key,
        sort.direction,
        now,
        credentialMap,
      ),
    [data.rows, search, sort.key, sort.direction, now, credentialMap],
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

  const [text, setText] = useQueryText(search.q, (q) =>
    onSearchChange({ q }, { replace: true }),
  );
  const change = (patch: Partial<MirrorsSearch>) => onSearchChange(patch);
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

  // Announce the count once per distinct result (never on the first load: the table says it itself).
  const lastCount = useRef<string | null>(null);
  useEffect(() => {
    if (status !== "ready") return;
    const key = `${filtered.length}:${applied}`;
    if (lastCount.current !== null && lastCount.current !== key)
      announce(t.resultAnnouncement(filtered.length), {
        politeness: "polite",
        key: "mirrors:count",
      });
    lastCount.current = key;
  }, [status, filtered.length, applied, announce, t]);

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
            : describe(error).reason,
        ),
      );
    }
  };

  const columns = useMemo(
    () =>
      mirrorColumns({
        messages: t,
        zone: iana,
        now,
        canAdmin,
        canHardDelete,
        atLimitReason,
        credentials: credentialMap,
        onOpen: (r) => onOpen(r.id),
        onEdit,
        onRemove: setRemoving,
        onRestore: (r) => void doRestore(r),
        onPurge: setPurging,
        onCopyAddress: (r) => void copyAddress(r),
      }),
    // The callbacks are stable enough for a render-scoped memo; the data they close over is in the deps.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [
      iana,
      now,
      canAdmin,
      canHardDelete,
      atLimitReason,
      credentialMap,
      origin,
      t,
    ],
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

  // Before the header's own effect checks the title (PGH-05).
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

  const licensedClientIp = entitlements.data?.advanced_rbac === true;
  const allowlistHref = has("network_allowlist:write")
    ? settingsHref
    : undefined;

  const canCreate = canAdmin && !quota?.full;
  // Permission wins over the limit.
  const createGate = !canAdmin
    ? { unavailable: { reason: t.needsAdmin } }
    : atLimitReason
      ? { unavailable: { reason: atLimitReason } }
      : {};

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

  const addAction = {
    id: "add-mirror",
    label: t.addAction,
    onSelect: onAdd,
    ...createGate,
  };
  const firstUse =
    canCreate && status === "ready" && data.rows.length === 0 && applied === 0;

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
        {noStorage ? (
          <StorageBanner canWrite={has("bucket:write")} href={storageHref} />
        ) : null}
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
              const next = asList(v) as RegistryState[];
              const joined = joinList(next);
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
                  message: t.loadError(describe(data.failed[0]?.error).reason),
                  onRetry: data.refetch,
                },
              }
            : { status })}
          refreshing={data.isFetching && !data.isPending}
          scroll="self"
          className={`${LEDGER_MAX_H} isolate`}
          empty={empty}
        />
      </>
    );
  }

  const createForm =
    !forbidden && canAdmin ? (
      <CreateRegistryForm
        kind="mirror"
        open={creating}
        onOpenChange={(open) => {
          if (open) return;
          // A successful add has already moved to the new mirror's drawer: closing must not undo that.
          if (justCreated.current) justCreated.current = false;
          else onCloseOverlay();
        }}
        choice={search.new}
        onChoiceChange={(id) => onSearchChange({ new: id }, { replace: true })}
        tenantId={tenantId}
        tenantName={me.tenant.name}
        credentials={credentialMap ? creds.data : undefined}
        credentialsHref={credentialsHref}
        allowlistHref={allowlistHref}
        storageHref={storageHref}
        navigationBlocker={navigationBlocker}
        onCreated={(created) => {
          justCreated.current = true;
          onSearchChange({ mirror: created.id, new: undefined });
        }}
      />
    ) : null;

  const editForm =
    !forbidden && canAdmin && editing ? (
      <EditRegistryForm
        registry={editing}
        tenantId={tenantId}
        tenantName={me.tenant.name}
        credentials={credentialMap ? creds.data : undefined}
        credentialsHref={credentialsHref}
        allowlistHref={allowlistHref}
        storageHref={storageHref}
        navigationBlocker={navigationBlocker}
        onClose={onCloseEdit}
        onSaved={onCloseEdit}
      />
    ) : null;

  if (formHeading)
    return (
      <div data-slot="mirrors" className="flex min-w-0 flex-col gap-4">
        <PageHeader variant="object" routeKey={MIRRORS_ROUTE_KEY}>
          <PageHeaderTitle>{formHeading}</PageHeaderTitle>
          <PageHeaderDescription>
            {createPage ? createCopy.description : editCopy.description}
          </PageHeaderDescription>
        </PageHeader>
        <StickyScope>
          <div className="flex min-w-0 flex-col gap-8">
            {createPage ? createForm : editForm}
            {/* Changes to the keys and ranges are made on the spot, so they sit below the form and are not saved with it. */}
            {editPage && editing ? (
              <MirrorEditSections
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
    <div data-slot="mirrors" className="flex min-w-0 flex-col gap-4">
      <PageHeader variant="list" routeKey={MIRRORS_ROUTE_KEY}>
        <PageHeaderTitle>{t.pageTitle}</PageHeaderTitle>
        {quota && !forbidden ? (
          <PageHeaderBadges
            chips={[
              <Chip key="mirrors" title={t.mirrorChipNote}>
                {t.mirrorChip(quota.used, quota.max)}
              </Chip>,
            ]}
          />
        ) : null}
        <PageHeaderDescription>
          <MirrorsDescription tenant={me.tenant.name} />
        </PageHeaderDescription>
        {!forbidden ? (
          // The first-use empty state carries its own primary Add: the header's steps back to secondary (EMP-02).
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

      {!forbidden && selected && !creating ? (
        <MirrorDrawer
          registry={selected}
          tenantId={tenantId}
          tenantName={me.tenant.name}
          zone={iana}
          now={now}
          origin={origin}
          homebrewMetadata={homebrewMetadata}
          credential={
            selected.upstream_credential_id
              ? credentialMap?.get(selected.upstream_credential_id)
              : undefined
          }
          credentialsReadable={credentialsKnown}
          credentialsHref={credentialsHref}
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
          onPurgeCache={() => setPurgingCache(selected)}
        />
      ) : null}

      {removing ? (
        <RemoveRegistryDialog
          registry={removing}
          noun="mirror"
          tenantId={tenantId}
          tenantName={me.tenant.name}
          origin={origin}
          onClose={() => setRemoving(null)}
          onDone={() => setRemoving(null)}
        />
      ) : null}
      {purgingCache ? (
        <PurgeCacheDialog
          registry={purgingCache}
          tenantId={tenantId}
          tenantName={me.tenant.name}
          origin={origin}
          onClose={() => setPurgingCache(null)}
          onDone={() => setPurgingCache(null)}
        />
      ) : null}
      {purging ? (
        <PurgeRegistryDialog
          registry={purging}
          noun="mirror"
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

/** The page description: the tenant name is set apart and named a tenant. */
function MirrorsDescription({ tenant }: { tenant: string }) {
  return (
    <Trans
      id="mirrors.description"
      comment="Description under the Mirrors heading. The placeholder is the tenant name, shown emphasized. The upstream is the external registry a mirror fetches from."
    >
      Mirrors are registries Kurra caches from an upstream. Clients in the{" "}
      <TenantName>{tenant}</TenantName> tenant point at the mirror instead of
      the upstream, and Kurra fetches each package on the first request and
      serves its own copy after that.
    </Trans>
  );
}
