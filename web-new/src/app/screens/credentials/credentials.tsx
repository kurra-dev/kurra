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
import { resolveZone } from "@/components/datetime-picker";
import { EmptyState } from "@/components/empty-state";
import { Icon } from "@/components/icon";
import { InlineAlert } from "@/components/inline-alert";
import {
  PageHeader,
  PageHeaderActions,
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
import { useAuth } from "../../lib/auth";
import { TenantName } from "../../lib/tenant-name";
import {
  useCredentialsLedger,
  useRegistries,
  useUpstreamCredential,
} from "../../lib/queries/registries";
import {
  REGISTRY_STATES,
  type RegistryState,
} from "../../lib/types-registries";
import { useTimeZonePreference } from "../../lib/use-time-zone";
import type { FilterOption } from "../activity/filter-options";
import { FilterMulti } from "../activity/filters";
import { asList, useQueryText } from "../registry-common/use-query-text";
import { PERM } from "../registry-common/registry-model";
import { CredentialDrawer } from "./credential-drawer";
import {
  CreateCredentialDialog,
  EditCredentialDialog,
  RotateSecretDialog,
} from "./credential-dialogs";
import { credentialColumns, type UsageReason } from "./columns";
import {
  SCHEMES,
  SCHEME_LABEL,
  activeUses,
  applyFilters,
  appliedFilterCount,
  effectiveSort,
  schemeName,
  mirrorUseLabel,
  serverSendsUsage,
  sortRows,
  usageByCredential,
  usageFromCredentials,
  type MirrorUse,
} from "./credentials-model";
import {
  joinList,
  splitList,
  type CredentialsSearch,
  type SortKey,
} from "./credentials-state";
import { useCredentialsMessages } from "./credentials.messages";
import { DeleteCredentialDialog } from "./delete-dialog";
import type { UpstreamCredential } from "../../lib/types-registries";
import { useApiErrorCopy } from "../../lib/api-error-copy";

const PERM_WRITE = "credentials:write";
const ALL_STATES: readonly RegistryState[] = REGISTRY_STATES;
const ACTIVE_ONLY: readonly RegistryState[] = ["active"];

export interface CredentialsProps {
  /** The URL's params: search, filters, sort, the open credential and the dialogs. */
  search: CredentialsSearch;
  /** Merge these into the URL (a key set to undefined is removed). `replace` rewrites the entry instead of pushing. */
  onSearchChange: (
    patch: Partial<CredentialsSearch>,
    options?: { replace?: boolean },
  ) => void;
  /** The Mirrors page's path (the nav entry), for the links to the mirrors using a credential. */
  mirrorsPath: string;
}

const SCHEME_OPTIONS: FilterOption[] = SCHEMES.map((value) => ({
  value,
  label: SCHEME_LABEL[value],
}));

/**
 * Registry > Credentials: the tenant's named upstream credentials as one ledger, with the mirrors that use each. A row opens an
 * inspector drawer; Add, Edit and Rotate secret are dialogs; Delete is refused while a mirror uses the credential. Secrets are
 * write-only: nothing here ever holds or shows one beyond the dialog's masked entry. Plain props, not the router. See ./README.md.
 */
export function Credentials({
  search,
  onSearchChange,
  mirrorsPath,
}: CredentialsProps) {
  const t = useCredentialsMessages();
  const errorCopy = useApiErrorCopy();
  const USE_OPTIONS: FilterOption[] = (["used", "unused"] as const).map(
    (value) => ({ value, label: t.useOptions[value] }),
  );
  const { me } = useAuth();
  const tenant = me.tenant.name;
  const toast = useToast();
  const announce = useAnnounce();
  const has = (p: string) => me.permissions.includes(p);
  const canRead = has(PERM.credentials);
  const canWrite = has(PERM_WRITE);
  const canSeeMirrors = has(PERM.read);
  const tenantId = me.tenant.id;
  const [zone] = useTimeZonePreference();
  const iana = resolveZone(zone);

  const sort = effectiveSort(search);
  const schemes = splitList(search.scheme);
  const uses = splitList(search.use);
  // Only the server's own order (name, ascending) and no client-side filter can stop at the first pages.
  const needsAll =
    sort.key !== "name" || sort.direction !== "asc" || uses.length > 0;
  const creds = useCredentialsLedger(
    tenantId,
    canRead,
    { q: search.q, scheme: schemes },
    needsAll,
  );
  const loaded = useMemo(() => creds.rows, [creds.rows]);
  const serverUsage = serverSendsUsage(loaded);
  // A newer server sends the usage on each credential, so the mirrors list is only for names (the active ones); an older one
  // leaves the usage to be derived from every mirror in every state.
  const mirrors = useRegistries(
    tenantId,
    "mirror",
    serverUsage ? ACTIVE_ONLY : ALL_STATES,
    canRead && canSeeMirrors && creds.isSuccess && loaded.length > 0,
  );
  const [deleting, setDeleting] = useState<UpstreamCredential | null>(null);
  const justCreated = useRef(false);

  useLayoutEffect(() => {
    const previous = document.title;
    document.title = t.documentTitle;
    return () => {
      document.title = previous;
    };
  }, [t.documentTitle]);

  // A deep link to a credential the loaded pages do not hold (a long, paged list) is read by id.
  const wantedId = [search.credential, search.edit, search.rotate].find(
    (id) => id !== undefined && !loaded.some((c) => c.id === id),
  );
  const extra = useUpstreamCredential(
    tenantId,
    wantedId,
    canRead && creds.paged && creds.hasMore,
  );
  const rows = loaded;
  const known = useMemo(
    () =>
      extra.data && !loaded.some((c) => c.id === extra.data.id)
        ? [...loaded, extra.data]
        : loaded,
    [loaded, extra.data],
  );

  // Which mirrors use each credential. From the server when it sends it (everyone with credentials:read, no registries:read
  // needed); else known only with registries:read and every state loaded.
  const usageReason: UsageReason = serverUsage
    ? null
    : !canSeeMirrors
      ? "permission"
      : mirrors.failed.length > 0
        ? mirrors.forbidden && mirrors.allFailed
          ? "permission"
          : "error"
        : mirrors.isPending
          ? "pending"
          : null;
  const usage = useMemo(
    () =>
      serverUsage
        ? usageFromCredentials(known, mirrors.rows)
        : usageReason === null
          ? usageByCredential(mirrors.rows)
          : undefined,
    [serverUsage, known, usageReason, mirrors.rows],
  );
  const mirrorsById = useMemo(
    () =>
      new Map<string, MirrorUse>(
        mirrors.rows.map((m) => [
          m.id,
          {
            id: m.id,
            state: m.state,
            name: m.display_name,
            ecosystem: m.ecosystem,
          },
        ]),
      ),
    [mirrors.rows],
  );

  const forbidden =
    !canRead || (creds.error instanceof APIError && creds.error.status === 403);
  const status = forbidden
    ? "ready"
    : creds.isError
      ? "error"
      : creds.isPending
        ? "loading"
        : "ready";

  const filtered = useMemo(
    () =>
      sortRows(
        applyFilters(rows, search, usage),
        sort.key,
        sort.direction,
        usage,
      ),
    [rows, search, usage, sort.key, sort.direction],
  );
  const applied = appliedFilterCount(search);
  const showRotation = rows.some((c) => c.secret_rotated_at !== undefined);

  const [text, setText] = useQueryText(search.q, (q) =>
    onSearchChange({ q }, { replace: true }),
  );
  const change = (patch: Partial<CredentialsSearch>) => onSearchChange(patch);
  const clearAll = () => {
    setText("");
    change({ q: undefined, scheme: undefined, use: undefined });
  };

  const onOpen = (id: string) =>
    onSearchChange({
      credential: id,
      new: undefined,
      edit: undefined,
      rotate: undefined,
    });
  const onAdd = () =>
    onSearchChange({
      // A word, not "1": the router would parse a number and write it back quoted.
      new: "add",
      credential: undefined,
      edit: undefined,
      rotate: undefined,
    });
  const onCloseOverlay = () =>
    onSearchChange(
      {
        credential: undefined,
        new: undefined,
        edit: undefined,
        rotate: undefined,
      },
      { replace: true },
    );
  const onEdit = (c: UpstreamCredential) => onSearchChange({ edit: c.id });
  const onRotate = (c: UpstreamCredential) => onSearchChange({ rotate: c.id });
  const onCloseDialog = (key: "edit" | "rotate") =>
    onSearchChange({ [key]: undefined }, { replace: true });

  const chips: AppliedFilter[] = [
    ...schemes.map((v) => ({
      id: `scheme:${v}`,
      label: t.chip(
        t.filterScheme,
        SCHEME_OPTIONS.find((o) => o.value === v)?.label ?? v,
      ),
      onRemove: () =>
        change({ scheme: joinList(schemes.filter((x) => x !== v)) }),
    })),
    ...uses.map((v) => ({
      id: `use:${v}`,
      label: t.chip(
        t.filterUse,
        USE_OPTIONS.find((o) => o.value === v)?.label ?? v,
      ),
      onRemove: () => change({ use: joinList(uses.filter((x) => x !== v)) }),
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
  useEffect(() => {
    if (status !== "ready" || forbidden) return;
    const key = `${filtered.length}:${applied}`;
    if (lastCount.current !== null && lastCount.current !== key)
      announce(t.resultAnnouncement(filtered.length), {
        politeness: "polite",
        key: "credentials:count",
      });
    lastCount.current = key;
  }, [status, forbidden, filtered.length, applied, announce, t]);

  const copyName = async (c: UpstreamCredential) => {
    try {
      await navigator.clipboard.writeText(c.name);
      toast.success(t.copiedName);
    } catch {
      toast.error(t.copyFailed);
    }
  };

  const columns = useMemo(
    () =>
      credentialColumns({
        messages: t,
        zone: iana,
        canWrite,
        showRotation,
        canOpenMirrors: canSeeMirrors,
        usage,
        usageReason,
        mirrorsPath,
        onOpen: (c) => onOpen(c.id),
        onEdit,
        onRotate,
        onDelete: setDeleting,
        onCopyName: (c) => void copyName(c),
      }),
    // The callbacks are stable enough for a render-scoped memo; the data they close over is in the deps.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [
      t,
      iana,
      canWrite,
      showRotation,
      canSeeMirrors,
      usage,
      usageReason,
      mirrorsPath,
    ],
  );

  const find = (id: string | undefined) =>
    id ? known.find((c) => c.id === id) : undefined;
  const selected = find(search.credential);
  const editing = find(search.edit);
  const rotating = find(search.rotate);
  const creating = search.new !== undefined;
  // Not in the loaded rows: gone, unless a paged list simply has not reached it (then the by-id read decides).
  const lookingUp =
    creds.paged && creds.hasMore && (extra.isPending || extra.isFetching);
  const missing =
    search.credential !== undefined &&
    !selected &&
    creds.isSuccess &&
    !creds.isFetching &&
    !lookingUp;

  const usedByOf = (c: UpstreamCredential) =>
    usage ? (usage.get(c.id) ?? []) : undefined;

  // The active mirrors a check can run against: the ones using the credential, else any this person can list.
  const verifyCandidates = (c: UpstreamCredential) => {
    const using = (usedByOf(c) ?? []).filter((m) => m.state === "active");
    const list: MirrorUse[] =
      using.length > 0
        ? using
        : canSeeMirrors
          ? mirrors.rows
              .filter((m) => m.state === "active" && m.upstream_url)
              .map((m) => ({
                id: m.id,
                state: m.state,
                name: m.display_name,
                ecosystem: m.ecosystem,
              }))
          : [];
    return list.map((m) => ({
      id: m.id,
      label: mirrorUseLabel(m, t.mirrorFallback),
    }));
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
            ? { action: { label: t.addAction, onSelect: onAdd } }
            : {}),
        };

  const addAction = {
    id: "add-credential",
    label: t.addAction,
    onSelect: onAdd,
    ...(canWrite ? {} : { unavailable: { reason: t.needsWrite } }),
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
              creds.paged ? t.searchPlaceholderServer : t.searchPlaceholder
            }
            query={text}
            onQueryChange={setText}
          />
          <ToolbarFilter
            id="scheme"
            priority={1}
            label={t.filterScheme}
            value={schemes}
            onValueChange={(v) => change({ scheme: joinList(asList(v)) })}
          >
            {({ value, onValueChange }) => (
              <FilterMulti
                badge={false}
                label={t.filterScheme}
                options={SCHEME_OPTIONS}
                value={asList(value)}
                onValueChange={onValueChange}
              />
            )}
          </ToolbarFilter>
          {usage ? (
            <ToolbarFilter
              id="use"
              priority={2}
              label={t.filterUse}
              value={uses}
              onValueChange={(v) => change({ use: joinList(asList(v)) })}
            >
              {({ value, onValueChange }) => (
                <FilterMulti
                  badge={false}
                  label={t.filterUse}
                  options={USE_OPTIONS}
                  value={asList(value)}
                  onValueChange={onValueChange}
                />
              )}
            </ToolbarFilter>
          ) : null}
          <ToolbarAction
            priority={1}
            action={{
              id: "refresh",
              label: t.refreshAction,
              variant: "ghost",
              leading: <Icon name="retry" size={16} />,
              onSelect: () => {
                void creds.refetch();
                mirrors.refetchAll();
              },
            }}
          />
        </Toolbar>

        {usageReason === "error" ? (
          <InlineAlert tone="warning" insertion="dynamic">
            <span>{t.usageError}</span>{" "}
            <Button onClick={mirrors.refetch}>{t.retry}</Button>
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
          getRowLabel={(c) => t.rowLabel(c.name, schemeName(c.scheme))}
          onRowActivate={(c) => onOpen(c.id)}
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
                  message: (
                    <>
                      <b>{t.loadErrorTitle}</b> {errorCopy(creds.error).reason}
                    </>
                  ),
                  onRetry: () => void creds.refetch(),
                },
              }
            : { status })}
          refreshing={creds.isFetching && !creds.isPending}
          scroll="self"
          className="max-h-[36rem] isolate"
          empty={empty}
        />
        {creds.paged && status === "ready" ? (
          <div
            data-slot="credentials-paging"
            className="flex flex-wrap items-center gap-3"
          >
            <span className="text-small text-fg-muted">
              {t.showingOf(rows.length, creds.total ?? rows.length)}
            </span>
            {creds.hasMore ? (
              <Button
                onClick={creds.loadMore}
                loading={creds.isFetchingNextPage}
              >
                {creds.isFetchingNextPage ? t.loadingMore : t.loadMore}
              </Button>
            ) : null}
          </div>
        ) : null}
      </>
    );
  }

  return (
    <div data-slot="credentials" className="flex min-w-0 flex-col gap-4">
      <PageHeader variant="list" routeKey={t.routeKey}>
        <PageHeaderTitle>{t.pageTitle}</PageHeaderTitle>
        <PageHeaderDescription>
          <Trans
            id="credentials.description"
            comment="Description under the page title. A mirror is a registry that fetches packages from an upstream. The placeholder is the name of the tenant, shown emphasized. kurra is the product name."
          >
            An upstream credential is a stored secret that kurra uses to
            authenticate to an upstream. Many mirrors in the{" "}
            <TenantName>{tenant}</TenantName> tenant can use the same one. The
            secret is write-only: once saved, kurra never shows it again.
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
        <CreateCredentialDialog
          open={creating}
          onOpenChange={(open) => {
            if (open) return;
            // A successful add has already moved to the new credential's drawer: closing must not undo that.
            if (justCreated.current) justCreated.current = false;
            else onCloseOverlay();
          }}
          tenantId={tenantId}
          tenantName={me.tenant.name}
          onCreated={(created) => {
            justCreated.current = true;
            onSearchChange({ credential: created.id, new: undefined });
          }}
        />
      ) : null}

      {!forbidden && canWrite && editing ? (
        <EditCredentialDialog
          credential={editing}
          tenantId={tenantId}
          tenantName={me.tenant.name}
          onClose={() => onCloseDialog("edit")}
          onSaved={() => onCloseDialog("edit")}
        />
      ) : null}

      {!forbidden && canWrite && rotating ? (
        <RotateSecretDialog
          credential={rotating}
          tenantId={tenantId}
          tenantName={me.tenant.name}
          usedBy={usage ? activeUses(usage.get(rotating.id)) : null}
          onClose={() => onCloseDialog("rotate")}
          onRotated={() => onCloseDialog("rotate")}
        />
      ) : null}

      {!forbidden && selected && !creating ? (
        <CredentialDrawer
          credential={selected}
          tenantId={tenantId}
          tenantName={me.tenant.name}
          zone={iana}
          usedBy={usedByOf(selected)}
          usageReason={usageReason}
          mirrorsPath={mirrorsPath}
          canOpenMirrors={canSeeMirrors}
          canListMirrors={canSeeMirrors}
          verifyCandidates={verifyCandidates(selected)}
          canWrite={canWrite}
          onClose={onCloseOverlay}
          onEdit={() => onEdit(selected)}
          onRotate={() => onRotate(selected)}
          onDelete={() => setDeleting(selected)}
        />
      ) : null}

      {!forbidden && canWrite && deleting ? (
        <DeleteCredentialDialog
          credential={deleting}
          tenantId={tenantId}
          tenantName={me.tenant.name}
          usedBy={usedByOf(deleting)}
          mirrorsById={mirrorsById}
          canOpenMirrors={canSeeMirrors}
          mirrorsPath={mirrorsPath}
          onClose={() => setDeleting(null)}
          onDone={() => {
            if (search.credential === deleting.id) onCloseOverlay();
            setDeleting(null);
          }}
        />
      ) : null}
    </div>
  );
}
