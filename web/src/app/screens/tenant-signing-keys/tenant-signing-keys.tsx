import { useMemo, type ReactNode } from "react";

import { Chip } from "@/components/chip-scoped-label";
import { EmptyState } from "@/components/empty-state";
import { Icon } from "@/components/icon";
import { Link } from "@/components/link";
import {
  PageHeader,
  PageHeaderDescription,
  PageHeaderTitle,
} from "@/components/page-header";
import { Table, type TableColumn } from "@/components/table";
import {
  Toolbar,
  ToolbarAction,
  ToolbarSearch,
  type AppliedFilter,
} from "@/components/toolbar";

import { APIError } from "../../lib/api";
import { useApiErrorCopy } from "../../lib/api-error-copy";
import { useTenantMe } from "../../lib/auth";
import { LEDGER_MAX_H } from "../../lib/ledger-height";
import { useTenantSigningKeys } from "../../lib/queries/signing-keys";
import { Timestamp } from "../../lib/timestamp";
import type {
  SigningKeyType,
  TenantSigningKey,
} from "../../lib/types-registries";
import { useDocumentTitle } from "../../lib/use-document-title";
import { PERM } from "../registry-common/registry-model";
import { useQueryText } from "../registry-common/use-query-text";
import {
  useSigningKeysMessages,
  type SigningKeysMessages,
} from "../registry-common/signing-keys.messages";
import { TenantKeyDrawer } from "./tenant-keys-drawer";
import {
  findTenantKey,
  liveRegistrations,
  matchesTenantKeyQuery,
  sortTenantKeys,
  tenantKeyName,
  tenantKeyStatus,
  toRow,
  type TenantKeyRow,
} from "./tenant-keys-model";
import type { TenantSigningKeysSearch } from "./tenant-keys-state";
import {
  useTenantKeysMessages,
  type TenantKeysMessages,
} from "./tenant-keys.messages";

export interface TenantSigningKeysProps {
  /** The URL's params: the search text and the key open in the drawer. */
  search: TenantSigningKeysSearch;
  /** Merge these into the URL (a key set to undefined is removed). `replace` rewrites the entry instead of pushing. */
  onSearchChange: (
    patch: Partial<TenantSigningKeysSearch>,
    options?: { replace?: boolean },
  ) => void;
}

const PLAIN_CLICK = (event: {
  button: number;
  metaKey: boolean;
  ctrlKey: boolean;
  shiftKey: boolean;
  altKey: boolean;
}) =>
  event.button === 0 &&
  !event.metaKey &&
  !event.ctrlKey &&
  !event.shiftKey &&
  !event.altKey;

function columns(
  t: TenantKeysMessages,
  keys: SigningKeysMessages,
  onOpen: (k: TenantSigningKey) => void,
): readonly TableColumn<TenantKeyRow>[] {
  const statusName = (k: TenantSigningKey) => {
    const status = tenantKeyStatus(k);
    return status === "revoked"
      ? keys.revoked
      : status === "expired"
        ? keys.expired
        : keys.active;
  };
  return [
    {
      id: "name",
      header: keys.colLabel,
      identity: true,
      priority: 1,
      minWidth: 160,
      sortable: true,
      sortValue: (k) => tenantKeyName(k),
      cell: (k) => (
        <Link
          href={`?key=${encodeURIComponent(k.fingerprint)}`}
          truncate
          onClick={(event) => {
            // A plain click opens the drawer in place; a modified one (new tab) follows the href.
            if (!PLAIN_CLICK(event)) return;
            event.preventDefault();
            onOpen(k);
          }}
        >
          {tenantKeyName(k)}
        </Link>
      ),
    },
    {
      id: "status",
      header: keys.colStatus,
      priority: 1,
      width: 112,
      sortable: true,
      sortValue: (k) => statusName(k),
      cell: (k) => <Chip>{statusName(k)}</Chip>,
    },
    {
      id: "registries",
      header: t.colRegistries,
      priority: 1,
      width: 136,
      sortable: true,
      sortValue: (k) => liveRegistrations(k).length,
      cell: (k) => {
        const n = liveRegistrations(k).length;
        return n === 0 ? (
          <span className="text-fg-muted">{t.none}</span>
        ) : (
          t.registryCount(n)
        );
      },
    },
    {
      id: "kind",
      header: keys.colKind,
      priority: 3,
      hiddenByDefault: true,
      width: 168,
      sortable: true,
      sortValue: (k) => keys.typeName(k.key_type as SigningKeyType),
      cell: (k) => keys.typeName(k.key_type as SigningKeyType),
    },
    {
      id: "key-id",
      header: keys.factKeyId,
      priority: 2,
      width: 176,
      mono: true,
      sortable: true,
      sortValue: (k) => k.key_id,
      cell: (k) => k.key_id,
    },
    {
      id: "fingerprint",
      header: keys.factFingerprint,
      priority: 3,
      width: 232,
      mono: true,
      truncate: "middle",
      sortable: true,
      sortValue: (k) => k.fingerprint,
      cell: (k) => k.fingerprint,
    },
    {
      id: "algorithm",
      header: keys.factAlgorithm,
      priority: 3,
      width: 104,
      sortable: true,
      sortValue: (k) => k.algorithm,
      cell: (k) => keys.algorithm(k.algorithm, k.bits),
    },
    {
      id: "expires",
      header: keys.factExpires,
      priority: 3,
      hiddenByDefault: true,
      width: 128,
      sortable: true,
      sortValue: (k) => k.expires_at_key,
      cell: (k) =>
        k.expires_at_key ? (
          <Timestamp iso={k.expires_at_key} format="date" />
        ) : (
          <span className="text-fg-muted">{keys.noExpiry}</span>
        ),
    },
  ];
}

/**
 * Registry > Signing keys: every key the tenant has registered, once however many registries trust it. A row opens an
 * inspector drawer listing the registries it is on, each linking to that registry's own signing keys page, where keys
 * are registered and revoked. Plain props, not the router. See ./README.md.
 */
export function TenantSigningKeys({
  search,
  onSearchChange,
}: TenantSigningKeysProps) {
  const t = useTenantKeysMessages();
  const keys = useSigningKeysMessages();
  const errorCopy = useApiErrorCopy();
  const me = useTenantMe();
  const canAdmin = me.permissions.includes(PERM.admin);
  const list = useTenantSigningKeys(me.tenant.id, canAdmin);
  useDocumentTitle(t.documentTitle);

  const all = useMemo(
    () => sortTenantKeys(list.data?.data ?? []).map(toRow),
    [list.data],
  );
  const rows = useMemo(
    () => all.filter((k) => matchesTenantKeyQuery(k, search.q)),
    [all, search.q],
  );
  // A key opened in the drawer stays open when the search moves it out of the rows.
  const shown = findTenantKey(all, search.key);
  const [text, setText] = useQueryText(search.q, (q) =>
    onSearchChange({ q }, { replace: true }),
  );
  const searching = Boolean(search.q?.trim());
  const clearSearch = () => {
    setText("");
    onSearchChange({ q: undefined });
  };
  const chips: AppliedFilter[] = searching
    ? [
        {
          id: "q",
          label: t.searchChip(search.q!.trim()),
          onRemove: clearSearch,
        },
      ]
    : [];
  const open = (k: TenantSigningKey) => onSearchChange({ key: k.fingerprint });
  const forbidden =
    !canAdmin || (list.error instanceof APIError && list.error.status === 403);
  const status = forbidden
    ? "ready"
    : list.isError
      ? "error"
      : list.isPending
        ? "loading"
        : "ready";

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
          onClearAll={clearSearch}
        >
          <ToolbarSearch
            aria-label={t.searchLabel}
            placeholder={t.searchPlaceholder}
            query={text}
            onQueryChange={setText}
          />
          <ToolbarAction
            priority={1}
            action={{
              id: "refresh",
              label: t.refreshAction,
              variant: "ghost",
              leading: <Icon name="retry" size={16} />,
              onSelect: () => void list.refetch(),
            }}
          />
        </Toolbar>
        <Table<TenantKeyRow>
          variant="ledger"
          aria-label={t.tableLabel}
          columns={columns(t, keys, open)}
          rows={rows}
          clientSort
          getRowLabel={(k) => t.rowLabel(tenantKeyName(k))}
          onRowActivate={open}
          {...(status === "error"
            ? {
                status: "error" as const,
                error: {
                  message: (
                    <>
                      <b>{t.loadErrorTitle}</b> {errorCopy(list.error).reason}
                    </>
                  ),
                  onRetry: () => void list.refetch(),
                },
              }
            : { status })}
          refreshing={list.isFetching && !list.isPending}
          scroll="self"
          className={`${LEDGER_MAX_H} isolate`}
          empty={
            searching
              ? {
                  variant: "no-match",
                  title: t.noMatchTitle,
                  activeFilterCount: 1,
                  onClearFilters: clearSearch,
                }
              : {
                  variant: "no-data",
                  title: t.emptyTitle,
                  description: t.emptyDescription,
                }
          }
        />
      </>
    );
  }

  return (
    <div
      data-slot="tenant-signing-keys"
      className="flex min-w-0 flex-col gap-4"
    >
      <PageHeader variant="list" routeKey={t.routeKey}>
        <PageHeaderTitle>{t.pageTitle}</PageHeaderTitle>
        <PageHeaderDescription>{t.description}</PageHeaderDescription>
      </PageHeader>
      {body}
      {!forbidden && shown ? (
        <TenantKeyDrawer
          signingKey={shown}
          tenantName={me.tenant.name}
          onClose={() => onSearchChange({ key: undefined })}
        />
      ) : null}
    </div>
  );
}
