import { useEffect, useMemo, useRef, useState } from "react";
import { Trans } from "@lingui/react/macro";

import { Chip } from "@/components/chip-scoped-label";
import { ConfirmDialog, ConfirmName } from "@/components/confirm-dialog";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuRowActionsTrigger,
} from "@/components/dropdown-menu";
import { EcosystemTile } from "@/components/ecosystem-tile";
import { Icon } from "@/components/icon";
import { InlineAlert } from "@/components/inline-alert";
import {
  SectionHeader,
  SectionHeaderDescription,
  SectionHeaderTitle,
} from "@/components/section-header";
import { Table, type TableColumn } from "@/components/table";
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
import {
  needsConfirm,
  useEverHosted,
  useReleaseEverHosted,
} from "../../lib/queries/hosted";
import { Timestamp } from "../../lib/timestamp";
import type { EverHostedName, Registry } from "../../lib/types-registries";
import { chosenLabel, type FilterOption } from "../activity/filter-options";
import { FilterMulti } from "../activity/filters";
import { ecosystemName, tileProps } from "../package-detail/ecosystem";
import { asList, useQueryText } from "../registry-common/use-query-text";
import {
  appliedNameFilterCount,
  applyNameFilters,
  nameKey,
} from "./hosted-model";
import { joinList, splitList, type HostedSearch } from "./hosted-state";
import { useHostedMessages } from "./hosted.messages";

/** A table row needs an id: the ecosystem and the normalised name are the identity. */
type NameRow = EverHostedName & { id: string };

/**
 * Releasing an ever-hosted name lets the tenant's mirrors serve it again, which is the dependency-confusion risk the list
 * exists to prevent: always a typed confirmation. The first attempt asks the server without `confirm`; when versions may
 * still be hosted (409) the dialog says so and the same typed confirmation then sends `confirm=true`. The server records who
 * confirmed in the audit log.
 */
function ReleaseDialog({
  row,
  tenantId,
  tenantName,
  onClose,
}: {
  row: NameRow;
  tenantId: string;
  tenantName: string;
  onClose: () => void;
}) {
  const t = useHostedMessages();
  const apiError = useApiErrorCopy();
  const toast = useToast();
  const release = useReleaseEverHosted(tenantId);
  const [confirmNeeded, setConfirmNeeded] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const name = row.name;
  return (
    <ConfirmDialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      title={t.releaseTitle}
      scope={<Chip>{t.scope(tenantName)}</Chip>}
      effect={
        <Trans
          id="hosted.release-effect"
          comment="Effect line of the release dialog. The bold part is a package name. A mirror is a registry that caches packages from an upstream."
        >
          This removes{" "}
          <ConfirmName className="font-semibold">{name}</ConfirmName> from the
          previously published names, so mirrors in this tenant can serve a
          package with that name again.
        </Trans>
      }
      consequences={[
        t.releaseConsequenceRisk,
        t.releaseConsequenceReservation,
        t.releaseConsequenceAudit,
      ]}
      clientImpact={t.releaseClientImpact}
      confirmLabel={confirmNeeded ? t.releaseConfirmAnyway : t.releaseConfirm}
      target={{ kind: "single", name: row.name }}
      typed="always"
      showMatchStatus={false}
      impact={{
        tenantCount: 1,
        cachedItemCount: 0,
        credentialLastUsedAt: null,
      }}
      error={
        confirmNeeded || error ? (
          <InlineAlert
            tone={confirmNeeded ? "warning" : "error"}
            insertion="dynamic"
            title={
              confirmNeeded ? t.releaseConfirmNeededTitle : t.releaseFailedTitle
            }
          >
            {confirmNeeded ? t.releaseConfirmNeeded : error}
          </InlineAlert>
        ) : null
      }
      onError={(e) => {
        if (needsConfirm(e)) {
          setConfirmNeeded(true);
          setError(null);
          return;
        }
        setConfirmNeeded(false);
        setError(
          e instanceof APIError && e.status === 404
            ? t.releaseNotFound
            : apiError(e).reason,
        );
      }}
      onConfirm={async () => {
        await release.mutateAsync({
          ecosystem: row.ecosystem,
          name: row.name,
          confirm: confirmNeeded,
        });
        toast.success(t.released(row.name));
        onClose();
      }}
    />
  );
}

export interface EverHostedSectionProps {
  search: HostedSearch;
  onSearchChange: (
    patch: Partial<HostedSearch>,
    options?: { replace?: boolean },
  ) => void;
  tenantId: string;
  tenantName: string;
  zone: string;
  /** Registries already loaded, to name where a name was first published. */
  registries: readonly Registry[];
}

/**
 * The ever-hosted ledger, a section under the registries: every name ever published to a hosted registry of the tenant,
 * which the tenant's mirrors refuse to serve. Read and release need registries:admin, so the page renders it only for
 * that. The ledger scrolls itself (scroll="self") so it does not stack a second sticky header on the page.
 */
export function EverHostedSection({
  search,
  onSearchChange,
  tenantId,
  tenantName,
  zone,
  registries,
}: EverHostedSectionProps) {
  const t = useHostedMessages();
  const apiError = useApiErrorCopy();
  const announce = useAnnounce();
  const names = useEverHosted(tenantId, true);
  const [releasing, setReleasing] = useState<NameRow | null>(null);
  const { nq, neco } = search;
  const rows: NameRow[] = useMemo(
    () =>
      applyNameFilters(names.data ?? [], { nq, neco }).map((n) => ({
        ...n,
        id: nameKey(n),
      })),
    [names.data, nq, neco],
  );
  const applied = appliedNameFilterCount(search);
  const eco = splitList(neco);
  const byId = useMemo(
    () => new Map(registries.map((r) => [r.id, r.display_name])),
    [registries],
  );

  const ecosystemOptions: FilterOption[] = useMemo(() => {
    const present = new Set((names.data ?? []).map((n) => n.ecosystem));
    for (const v of splitList(neco)) present.add(v);
    return [...present]
      .map((value) => ({ value, label: ecosystemName(value) }))
      .sort((a, b) => a.label.localeCompare(b.label));
  }, [names.data, neco]);

  const [text, setText] = useQueryText(nq, (q) =>
    onSearchChange({ nq: q }, { replace: true }),
  );
  const clearAll = () => {
    setText("");
    onSearchChange({ nq: undefined, neco: undefined });
  };
  const chips: AppliedFilter[] = [
    ...eco.map((v) => ({
      id: `eco:${v}`,
      label: t.chip(t.filterEcosystem, chosenLabel(ecosystemOptions, v, "")),
      onRemove: () =>
        onSearchChange({ neco: joinList(eco.filter((x) => x !== v)) }),
    })),
    ...(nq?.trim()
      ? [
          {
            id: "q",
            label: t.searchChip(nq.trim()),
            onRemove: () => {
              setText("");
              onSearchChange({ nq: undefined });
            },
          },
        ]
      : []),
  ];

  const status = names.isError
    ? "error"
    : names.isPending
      ? "loading"
      : "ready";

  const lastCount = useRef<string | null>(null);
  useEffect(() => {
    if (status !== "ready") return;
    const key = `${rows.length}:${applied}`;
    if (lastCount.current !== null && lastCount.current !== key)
      announce(t.nameResultAnnouncement(rows.length), {
        politeness: "polite",
        key: "hosted:names:count",
      });
    lastCount.current = key;
  }, [status, rows.length, applied, announce, t]);

  const columns: readonly TableColumn<NameRow>[] = useMemo(
    () => [
      {
        id: "ecosystem",
        header: t.colEcosystem,
        priority: 1,
        sortable: true,
        sortValue: (r) => ecosystemName(r.ecosystem),
        width: 150,
        cell: (r) => (
          <EcosystemTile
            {...tileProps(r.ecosystem)}
            variant="named"
            size="sm"
          />
        ),
      },
      {
        id: "name",
        header: t.colName2,
        priority: 1,
        identity: true,
        sortable: true,
        sortValue: (r) => r.name,
        mono: true,
        minWidth: 220,
        truncate: "end" as const,
        cell: (r) => r.name,
      },
      {
        id: "first",
        header: t.colFirstPublished,
        priority: 2,
        sortable: true,
        sortValue: (r) => new Date(r.first_published_at),
        width: 170,
        cell: (r) => <Timestamp iso={r.first_published_at} timeZone={zone} />,
      },
      {
        id: "registry",
        header: t.colFirstRegistry,
        priority: 2,
        sortable: true,
        sortValue: (r) => byId.get(r.first_registry_id),
        minWidth: 180,
        truncate: "end" as const,
        cell: (r) =>
          byId.get(r.first_registry_id) ?? (
            <span className="text-fg-muted">{t.unknownRegistry}</span>
          ),
      },
      {
        id: "actions",
        header: t.colRelease,
        kind: "actions" as const,
        priority: 1,
        width: 56,
        cell: (r) => (
          <DropdownMenu>
            <DropdownMenuRowActionsTrigger rowName={r.name} />
            <DropdownMenuContent align="end">
              <DropdownMenuItem
                variant="danger"
                icon={<Icon name="undo" size={16} />}
                onSelect={() => setReleasing(r)}
              >
                {t.releaseAction}
              </DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        ),
      },
    ],
    [t, zone, byId],
  );

  return (
    <section
      aria-labelledby="hosted-names-heading"
      data-slot="hosted-names"
      className="flex min-w-0 flex-col gap-4"
    >
      <SectionHeader>
        <SectionHeaderTitle id="hosted-names-heading">
          {t.namesTitle}
        </SectionHeaderTitle>
        <SectionHeaderDescription>
          {t.namesDescription}
        </SectionHeaderDescription>
      </SectionHeader>
      <Toolbar
        aria-label={t.namesFiltersLabel}
        density="compact"
        sticky
        status={status === "loading" ? "loading" : "ready"}
        applied={chips}
        onClearAll={clearAll}
      >
        <ToolbarSearch
          secondary
          aria-label={t.namesSearchLabel}
          placeholder={t.namesSearchPlaceholder}
          query={text}
          onQueryChange={setText}
        />
        <ToolbarFilter
          id="ecosystem"
          priority={1}
          label={t.filterEcosystem}
          value={eco}
          onValueChange={(v) => onSearchChange({ neco: joinList(asList(v)) })}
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
            onSelect: () => void names.refetch(),
          }}
        />
      </Toolbar>
      <Table
        variant="ledger"
        aria-label={t.namesTableLabel}
        columns={columns}
        rows={rows}
        clientSort
        getRowLabel={(r) => t.namesRowLabel(r.name, ecosystemName(r.ecosystem))}
        {...(status === "error"
          ? {
              status: "error" as const,
              error: {
                message: t.namesLoadError(apiError(names.error).reason),
                onRetry: () => void names.refetch(),
              },
            }
          : { status })}
        refreshing={names.isFetching && !names.isPending}
        scroll="self"
        className={`${LEDGER_MAX_H} isolate`}
        empty={
          applied > 0
            ? {
                variant: "no-match" as const,
                title: t.namesNoMatchTitle,
                activeFilterCount: applied,
                onClearFilters: clearAll,
              }
            : {
                variant: "no-data" as const,
                title: t.namesEmptyTitle,
                description: t.namesEmptyDescription,
              }
        }
      />
      {releasing ? (
        <ReleaseDialog
          row={releasing}
          tenantId={tenantId}
          tenantName={tenantName}
          onClose={() => setReleasing(null)}
        />
      ) : null}
    </section>
  );
}
