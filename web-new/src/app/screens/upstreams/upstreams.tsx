import {
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";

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

import { useAuth } from "../../lib/auth";
import {
  useUpstreamCredentials,
  useUpstreamRows,
} from "../../lib/queries/upstreams";
import { useEntitlements } from "../../lib/queries/shell";
import type { UpstreamRow } from "../../lib/types-upstreams";
import { useTimeZonePreference } from "../../lib/use-time-zone";
import { chosenLabel, type FilterOption } from "../activity/filter-options";
import { FilterMulti } from "../activity/filters";
import { ecosystemName } from "../package-detail/ecosystem";
import { BuiltInRegistries } from "./built-in";
import { upstreamColumns } from "./columns";
import { CreateUpstreamDialog } from "./create-dialog";
import { DeleteUpstreamDialog } from "./delete-dialog";
import { UpstreamDrawer } from "./upstream-drawer";
import {
  ADD_ORDER,
  DEFAULT_BUILT_IN,
  applyFilters,
  appliedFilterCount,
  credentialByEcosystem,
  credentialByUpstream,
  effectiveSort,
  isUpstreamEcosystem,
  sortRows,
} from "./upstreams-model";
import {
  joinList,
  splitList,
  type SortKey,
  type UpstreamsSearch,
} from "./upstreams-state";
import { upstreamsMessages as t } from "./upstreams.messages";

export interface UpstreamsProps {
  /** The URL's params: search, ecosystem filter, sort, the open upstream and the Add dialog. */
  search: UpstreamsSearch;
  /** Merge these into the URL (a key set to undefined is removed). `replace` rewrites the entry instead of pushing. */
  onSearchChange: (
    patch: Partial<UpstreamsSearch>,
    options?: { replace?: boolean },
  ) => void;
  /** Same-app hrefs navigate inside the app; others load the old console. */
  openHref: (href: string) => void;
  /** Where Credentials and organization settings live (this app once they are ported, else the old console). */
  credentialsHref: string;
  settingsHref: string;
}

const asList = (v: unknown): string[] =>
  Array.isArray(v) ? [...v] : typeof v === "string" && v ? [v] : [];

/** The search box commits to the URL after a pause (replacing the entry), so typing is not a step Back undoes. */
function useQueryText(
  value: string | undefined,
  commit: (q: string | undefined) => void,
) {
  const [text, setText] = useState(value ?? "");
  const last = useRef(value);
  if (last.current !== value) {
    // The URL changed from outside (Clear all, Back): follow it.
    last.current = value;
    if ((value ?? "") !== text.trim()) setText(value ?? "");
  }
  useEffect(() => {
    const next = text.trim() || undefined;
    if (next === last.current) return;
    const timer = setTimeout(() => {
      last.current = next;
      commit(next);
    }, 250);
    return () => clearTimeout(timer);
    // `commit` is a fresh closure each render; the text is the trigger.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [text]);
  return [text, setText] as const;
}

/**
 * Registry > Upstreams: every registry this tenant mirrors (Docker, Helm, APT, Composer, RPM) as one ledger, with the
 * credential each uses and, for Docker and Helm, its health. A row opens in an inspector drawer; Add is a dialog that starts
 * from the ecosystem. Plain props, not the router, so it tests without one. See ./README.md.
 */
export function Upstreams({
  search,
  onSearchChange,
  openHref,
  credentialsHref,
  settingsHref,
}: UpstreamsProps) {
  const { me } = useAuth();
  const toast = useToast();
  const announce = useAnnounce();
  const has = (p: string) => me.permissions.includes(p);
  const canRead = has("upstreams:read");
  const canWrite = has("upstreams:write");
  const canSeeCredentials = has("credentials:read");
  const tenantId = me.tenant.id;
  const [zone] = useTimeZonePreference();
  const iana = resolveZone(zone);
  const origin = typeof window === "undefined" ? "" : window.location.origin;

  const data = useUpstreamRows(tenantId, canRead);
  const creds = useUpstreamCredentials(tenantId, canRead && canSeeCredentials);
  const entitlements = useEntitlements(me.organization.id);
  const [deleting, setDeleting] = useState<UpstreamRow | null>(null);
  const justCreated = useRef(false);

  // Before the header's own effect checks the title (PGH-05).
  useLayoutEffect(() => {
    const previous = document.title;
    document.title = t.documentTitle;
    return () => {
      document.title = previous;
    };
  }, []);

  const selectedId = search.upstream;
  const creating = search.new !== undefined;
  const onOpen = (id: string) =>
    onSearchChange({ upstream: id, new: undefined });
  const onAdd = () => onSearchChange({ new: "docker", upstream: undefined });
  const onCloseOverlay = () =>
    onSearchChange({ upstream: undefined, new: undefined }, { replace: true });
  const onCreated = (created: { id: string }) =>
    onSearchChange({ upstream: created.id, new: undefined });

  const forbidden = !canRead || data.forbidden;
  const byUpstream = useMemo(
    () => credentialByUpstream(creds.data),
    [creds.data],
  );
  const byEcosystem = useMemo(
    () => credentialByEcosystem(creds.data),
    [creds.data],
  );
  /** undefined: not readable (no permission, or the read failed); a Map once loaded. */
  const credentialsKnown = canSeeCredentials && creds.isSuccess;
  const credentialMap = credentialsKnown ? byUpstream : undefined;
  const credentialEcoMap = credentialsKnown ? byEcosystem : undefined;

  const sort = effectiveSort(search);
  const filtered = useMemo(
    () => sortRows(applyFilters(data.rows, search), sort.key, sort.direction),
    [data.rows, search, sort.key, sort.direction],
  );
  const applied = appliedFilterCount(search);
  const eco = splitList(search.eco);

  const ecosystemOptions: FilterOption[] = useMemo(() => {
    const present = new Set(data.rows.map((r) => r.ecosystem as string));
    for (const v of splitList(search.eco)) present.add(v);
    return [...present]
      .map((value) => ({ value, label: ecosystemName(value) }))
      .sort((a, b) => a.label.localeCompare(b.label));
  }, [data.rows, search.eco]);

  const [text, setText] = useQueryText(search.q, (q) =>
    onSearchChange({ q }, { replace: true }),
  );
  const change = (patch: Partial<UpstreamsSearch>) => onSearchChange(patch);
  const clearAll = () => {
    setText("");
    change({ q: undefined, eco: undefined });
  };

  const chips: AppliedFilter[] = [
    ...eco.map((v) => ({
      id: `eco:${v}`,
      label: t.chip(t.filterEcosystem, chosenLabel(ecosystemOptions, v, "")),
      onRemove: () => change({ eco: joinList(eco.filter((x) => x !== v)) }),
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
        key: "upstreams:count",
      });
    lastCount.current = key;
  }, [status, filtered.length, applied, announce]);

  const copyAddress = async (row: UpstreamRow) => {
    const value = usesHostnameRow(row)
      ? row.address
      : `${origin}/${row.ecosystem}/${row.address}/`;
    try {
      await navigator.clipboard.writeText(value);
      toast.success(t.copiedAddress);
    } catch {
      toast.error(t.copyFailed);
    }
  };

  const columns = useMemo(
    () =>
      upstreamColumns({
        zone: iana,
        canWrite,
        credentials: credentialMap,
        onOpen: (r) => onOpen(r.id),
        onDelete: setDeleting,
        onCopyAddress: (r) => void copyAddress(r),
        onManageCredential: () => openHref(credentialsHref),
      }),
    // copyAddress and the callbacks are stable enough for a render-scoped memo; the data they close over is in the deps.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [iana, canWrite, credentialMap, credentialsHref, origin],
  );

  const selected = selectedId
    ? data.rows.find((r) => r.id === selectedId)
    : undefined;
  const settled = !data.isPending && !data.isFetching;
  const missing =
    selectedId !== undefined &&
    !selected &&
    settled &&
    data.failed.length === 0;

  const builtIn = DEFAULT_BUILT_IN.filter(
    (b) =>
      (eco.length === 0 || eco.includes(b.ecosystem)) &&
      matchesQueryBuiltIn(b, search.q),
  ).map((b) => ({ id: b.ecosystem, ...b }));

  const entitled = entitlements.data;
  const allowlistHref =
    entitled?.private_network_allowlist && has("network_allowlist:write")
      ? settingsHref
      : undefined;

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
    id: "add-upstream",
    label: t.addAction,
    onSelect: onAdd,
    ...(canWrite ? {} : { unavailable: { reason: t.needsWrite } }),
  };
  const firstUse =
    canWrite && status === "ready" && data.rows.length === 0 && applied === 0;

  let body: ReactNode;
  if (forbidden) {
    body = (
      <EmptyState
        variant="no-permission"
        level={2}
        title={t.noPermissionTitle}
        description={t.noPermissionDescription}
        action={{
          label: t.noPermissionAction,
          onSelect: () => undefined,
          unavailable: { reason: t.noPermissionReason },
        }}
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
              {t.partialError(
                data.failed
                  .map((f) =>
                    f.store === "oci"
                      ? "Docker and Helm"
                      : ecosystemName(f.store),
                  )
                  .join(", "),
              )}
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
          getRowLabel={(r) => t.rowLabel(r.name, ecosystemName(r.ecosystem))}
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
                error: { message: t.loadError, onRetry: data.refetch },
              }
            : { status })}
          refreshing={data.isFetching && !data.isPending}
          virtualize={false}
          empty={empty}
        />

        <BuiltInRegistries rows={builtIn} credentials={credentialEcoMap} />
      </>
    );
  }

  return (
    <div data-slot="upstreams" className="flex min-w-0 flex-col gap-4">
      <PageHeader variant="list" routeKey={t.routeKey}>
        <PageHeaderTitle>{t.pageTitle}</PageHeaderTitle>
        <PageHeaderDescription>
          {t.description(me.tenant.name)}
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

      {!forbidden && canWrite ? (
        <CreateUpstreamDialog
          open={creating}
          onOpenChange={(open) => {
            if (open) return;
            console.log("CLOSE " + new Error().stack);
            // A successful add has already moved to the new upstream's drawer: closing must not undo that.
            if (justCreated.current) justCreated.current = false;
            else onCloseOverlay();
          }}
          ecosystem={
            isUpstreamEcosystem(search.new) ? search.new : ADD_ORDER[0]!
          }
          onEcosystemChange={(e) =>
            onSearchChange({ new: e }, { replace: true })
          }
          tenantId={tenantId}
          tenantName={me.tenant.name}
          privateRegistry={entitled?.private_registry}
          allowlistHref={allowlistHref}
          onCreated={(created) => {
            justCreated.current = true;
            onCreated(created);
          }}
        />
      ) : null}

      {!forbidden && selected && !creating ? (
        <UpstreamDrawer
          row={selected}
          tenantName={me.tenant.name}
          zone={iana}
          origin={origin}
          credential={
            credentialMap ? (credentialMap.get(selected.id) ?? null) : undefined
          }
          credentialsHref={credentialsHref}
          canWrite={canWrite}
          onClose={onCloseOverlay}
          onDelete={() => setDeleting(selected)}
        />
      ) : null}

      {deleting ? (
        <DeleteUpstreamDialog
          row={deleting}
          tenantId={tenantId}
          tenantName={me.tenant.name}
          origin={origin}
          credential={
            credentialMap ? (credentialMap.get(deleting.id) ?? null) : undefined
          }
          onClose={() => setDeleting(null)}
          onDeleted={(row) => {
            setDeleting(null);
            if (row.id === selectedId) onCloseOverlay();
          }}
        />
      ) : null}
    </div>
  );
}

const usesHostnameRow = (r: UpstreamRow) =>
  r.ecosystem === "docker" || r.ecosystem === "helm";

const matchesQueryBuiltIn = (
  b: { ecosystem: string; host: string },
  q: string | undefined,
) => {
  const needle = q?.trim().toLowerCase();
  if (!needle) return true;
  return (
    b.host.toLowerCase().includes(needle) ||
    ecosystemName(b.ecosystem).toLowerCase().includes(needle)
  );
};
