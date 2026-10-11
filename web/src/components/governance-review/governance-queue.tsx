import type { ComponentProps, MouseEvent } from "react";

import { CountBadge } from "@/components/count-badge";
import { EmptyState } from "@/components/empty-state";
import { EcosystemTile, ECOSYSTEM_NAMES } from "@/components/ecosystem-tile";
import type { Ecosystem } from "@/components/ecosystem-tile";
import { List, ListItem } from "@/components/list";
import { Table } from "@/components/table";
import type { TableColumn } from "@/components/table";
import { VerdictPill } from "@/components/verdict-pill";
import { cn } from "@/lib/utils";

import { useInternal } from "./governance-review.context";
import {
  ageSortValue,
  ageText,
  ecosystemProps,
} from "./governance-review.logic";
import type { GovernanceItem } from "./governance-review.types";

/** The queue of Quarantined versions: a listbox in the split, a Table below 1280 (GVR-08). */
export function GovernanceQueue({
  className,
  ref,
  ...rest
}: ComponentProps<"div">) {
  // eslint-disable-next-line lingui/no-unlocalized-strings -- component name for a developer error
  const g = useInternal("GovernanceQueue");
  const m = g.messages;
  const { statusProps } = g;
  const ready = (statusProps.status ?? "ready") === "ready";
  const empty = ready && g.visible.length === 0;
  const selected = g.item ? [g.item.id] : [];

  const ecosystemName = (i: GovernanceItem) =>
    ECOSYSTEM_NAMES[i.ecosystem as Ecosystem] ?? i.ecosystem;

  const columns: readonly TableColumn<GovernanceItem>[] = [
    {
      id: "name",
      header: m.columnName,
      cell: (r) => r.name,
      priority: 1,
      identity: true,
      mono: true,
      truncate: "middle",
      sortable: true,
      sortValue: (r) => r.name,
    },
    {
      id: "version",
      header: m.columnVersion,
      cell: (r) => r.version,
      priority: 1,
      sortable: true,
      sortValue: (r) => r.version,
      mono: true,
      truncate: "middle",
    },
    {
      id: "ecosystem",
      header: m.columnEcosystem,
      cell: (r) => ecosystemName(r),
      priority: 2,
      sortable: true,
      sortValue: (r) => ecosystemName(r),
    },
    {
      id: "status",
      header: m.columnStatus,
      kind: "status",
      priority: 1,
      cell: () => <VerdictPill verdict="quarantined" variant="glyph" />,
      statusLabel: () => m.statusLabel,
      // Every row is quarantined, so the order is the given one.
      sortable: true,
      sortValue: () => 0,
    },
    {
      id: "age",
      header: m.columnAge,
      cell: (r) => ageText(r.age, m.ageInQuarantine),
      priority: 2,
      sortable: true,
      sortValue: (r) => ageSortValue(r.age),
    },
  ];

  const onTableClick = (event: MouseEvent<HTMLDivElement>) => {
    const target = event.target as Element;
    if (target.closest('[data-slot="table-select-cell"]')) return;
    const row = target.closest<HTMLElement>("[data-row-id]");
    if (row?.dataset.rowId) g.openItem(row.dataset.rowId);
  };

  let body;
  if (empty) {
    body = (
      <div className="grid gap-2">
        <EmptyState
          variant="all-clear"
          size="sm"
          icon="check"
          title={m.emptyTitle}
          description={m.emptyDescription}
        />
        {g.lastReviewed ? (
          <p className="m-0 text-center text-small text-fg-muted">
            {g.lastReviewed}
          </p>
        ) : null}
      </div>
    );
  } else if (g.variant === "split") {
    body = (
      <List
        aria-label={m.queueLabel}
        selectionMode="single"
        selected={selected}
        onSelectedChange={(ids) => {
          if (ids[0]) g.selectItem(ids[0]);
        }}
        variant="two-line"
        density="compact"
        {...statusProps}
        items={g.visible}
        renderItem={(i) => (
          <ListItem
            key={i.id}
            id={i.id}
            leading={
              <EcosystemTile variant="glyph" {...ecosystemProps(i.ecosystem)} />
            }
            glyphLabel={ecosystemName(i)}
            aria-current={g.item?.id === i.id ? "true" : undefined}
            secondary={
              <span className="inline-flex min-w-0 items-center gap-2">
                <VerdictPill verdict="quarantined" />
                <span className="min-w-0 text-small text-fg-muted">
                  {ageText(i.age, m.ageInQuarantine)}
                </span>
              </span>
            }
          >
            {`${i.name} ${i.version}`}
          </ListItem>
        )}
      />
    );
  } else {
    body = (
      // Row activation by pointer; keyboard Enter is the Table's own `onRowActivate`.
      <div onClick={onTableClick}>
        <Table
          clientSort
          aria-label={m.queueLabel}
          density="compact"
          selectionMode="single"
          selected={selected}
          onSelectedChange={(ids) => {
            if (ids[0]) g.selectItem(ids[0]);
          }}
          onRowActivate={(r) => g.openItem(r.id)}
          columns={columns}
          rows={g.visible}
          getRowLabel={(r) => `${r.name} ${r.version}`}
          {...statusProps}
        />
      </div>
    );
  }

  return (
    <div
      data-slot="governance-queue"
      {...rest}
      ref={ref}
      className={cn("grid min-w-0 content-start gap-2", className)}
    >
      <div className="flex items-center gap-2">
        <h2
          ref={g.queueHeadingRef}
          tabIndex={-1}
          className="m-0 text-section text-fg-default focus-visible:outline-none"
        >
          {m.queueHeading}
        </h2>
        <CountBadge count={g.visible.length} />
      </div>
      {g.queueFilter}
      {body}
    </div>
  );
}
