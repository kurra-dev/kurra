import { useEffect, useMemo, useRef, useState } from "react";

import { Button } from "@/components/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuTrigger,
} from "@/components/dropdown-menu";
import { Table, type TableColumn } from "@/components/table";
import { useAnnounce } from "@/hooks";

import { useApiErrorCopy } from "../../lib/api-error-copy";
import { useMyActivity } from "../../lib/queries/account";
import { Timestamp } from "../../lib/timestamp";
import type { MyActivityEvent } from "../../lib/types-account";
import { formatAuditAction } from "../activity/format";
import { useAccountMessages } from "./account.messages";
import { PeriodFilter } from "../activity/filters";
import {
  isDefaultPeriod,
  periodBounds,
  type PeriodState,
} from "../activity/activity-state";
import { BOUNDED } from "./bounded";
import { MyRowDetail } from "./my-row-detail";
import { Section } from "./section";

const ALL = "all";

interface Row {
  id: string;
  event: MyActivityEvent;
}

/** The API has no event id: a row is keyed by what identifies it plus its place among identical ones. */
function toRows(events: readonly MyActivityEvent[]): Row[] {
  const seen = new Map<string, number>();
  return events.map((event) => {
    const base = `${event.created_at}|${event.action}|${event.artifact ?? ""}`;
    const n = seen.get(base) ?? 0;
    seen.set(base, n + 1);
    return { id: `${base}|${n}`, event };
  });
}

/** The person's own audit trail, newest first, one action filter and cursor "Load more". */
export function MyActivitySection({
  zone,
  zonePreference,
  onZoneChange,
}: {
  /** The IANA zone times are drawn in. */
  zone: string;
  /** The stored choice ("local", "utc" or an IANA name) the period picker's zone control edits. */
  zonePreference: string;
  onZoneChange: (zone: string) => void;
}) {
  const t = useAccountMessages();
  const errorCopy = useApiErrorCopy();
  const announce = useAnnounce();
  const [action, setAction] = useState(ALL);
  // The same default as Organization > Activity: the last 24 hours, a relative window anchored to the moment its
  // result set began so pages of one set share one window.
  const [period, setPeriod] = useState<PeriodState>({
    kind: "preset",
    id: "24h",
  });
  const [anchor, setAnchor] = useState(() => Date.now());
  const bounds = periodBounds(period, anchor);
  const activity = useMyActivity({
    action: action === ALL ? undefined : action,
    from: bounds.from,
    to: bounds.to,
  });
  const changePeriod = (next: PeriodState) => {
    setAnchor(Date.now());
    setPeriod(next);
  };
  const filtered = action !== ALL || !isDefaultPeriod(period);
  const clearFilters = () => {
    setAction(ALL);
    changePeriod({ kind: "preset", id: "24h" });
  };

  const rows = useMemo(
    () => toRows(activity.data?.pages.flatMap((p) => p.data) ?? []),
    [activity.data],
  );
  // The server derives the list from the whole window on every answer; a chosen action stays selectable regardless.
  const available = activity.data?.pages[0]?.meta.available_actions ?? [];
  const options =
    action !== ALL && !available.includes(action)
      ? [action, ...available]
      : available;

  const columns: readonly TableColumn<Row>[] = [
    {
      id: "when",
      header: t.colWhen,
      priority: 1,
      width: 220,
      sortable: true,
      sortValue: (r) => new Date(r.event.created_at),
      cell: (r) => <Timestamp iso={r.event.created_at} timeZone={zone} />,
    },
    {
      id: "action",
      header: t.colAction,
      priority: 1,
      identity: true,
      minWidth: 180,
      sortable: true,
      sortValue: (r) => formatAuditAction(r.event.action),
      cell: (r) => formatAuditAction(r.event.action),
    },
    {
      id: "resource",
      header: t.colResource,
      priority: 2,
      mono: true,
      minWidth: 160,
      sortable: true,
      sortValue: (r) => r.event.artifact,
      cell: (r) => r.event.artifact,
    },
    {
      id: "tenant",
      header: t.colActivityTenant,
      priority: 2,
      minWidth: 120,
      sortable: true,
      sortValue: (r) => r.event.tenant_name,
      cell: (r) => r.event.tenant_name,
    },
    {
      id: "details",
      header: t.colDetails,
      priority: 3,
      mono: true,
      minWidth: 200,
      sortable: true,
      sortValue: (r) => r.event.detail,
      cell: (r) => r.event.detail,
    },
  ];

  const status = activity.isError
    ? "error"
    : activity.isPending
      ? "loading"
      : "ready";

  // A page appended by Load more is announced; the first page is the page itself.
  const pages = activity.data?.pages.length ?? 0;
  const lastPages = useRef(pages);
  useEffect(() => {
    if (pages > 1 && pages > lastPages.current) {
      const added = activity.data?.pages[pages - 1]?.data.length ?? 0;
      announce(t.activityLoaded(added), {
        politeness: "polite",
        key: "account:activity",
      });
    }
    lastPages.current = pages;
  }, [pages, activity.data, announce, t]);

  return (
    <Section
      id="activity"
      title={t.sectionActivity}
      description={t.activityDescription}
    >
      <Table
        variant="ledger"
        aria-label={t.activityTableLabel}
        columns={columns}
        clientSort
        rows={rows}
        getRowLabel={(r) => formatAuditAction(r.event.action)}
        {...(status === "error"
          ? {
              status,
              error: {
                message: (
                  <>
                    <b>{t.activityErrorTitle}</b>{" "}
                    {errorCopy(activity.error).reason}
                  </>
                ),
                onRetry: () => void activity.refetch(),
              },
            }
          : { status })}
        refreshing={
          activity.isFetching &&
          !activity.isFetchingNextPage &&
          !activity.isPending
        }
        scroll="self"
        className={BOUNDED}
        renderDetail={(r) => <MyRowDetail event={r.event} zone={zone} />}
        toolbar={
          <>
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <Button trailing="chevron">
                  {t.actionFilterValue(
                    action === ALL ? t.actionAll : formatAuditAction(action),
                  )}
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="start">
                <DropdownMenuRadioGroup
                  aria-label={t.actionFilterLabel}
                  value={action}
                  onValueChange={(next) => setAction(next ?? ALL)}
                >
                  <DropdownMenuRadioItem value={ALL}>
                    {t.actionAll}
                  </DropdownMenuRadioItem>
                  {options.map((a) => (
                    <DropdownMenuRadioItem key={a} value={a}>
                      {formatAuditAction(a)}
                    </DropdownMenuRadioItem>
                  ))}
                </DropdownMenuRadioGroup>
              </DropdownMenuContent>
            </DropdownMenu>
            <PeriodFilter
              state={period}
              shown={{ from: bounds.from, to: bounds.shownTo }}
              onChange={changePeriod}
              zone={zonePreference}
              onZoneChange={onZoneChange}
            />
          </>
        }
        empty={
          filtered
            ? {
                variant: "no-match",
                title: t.activityNoMatchTitle,
                activeFilterCount:
                  (action === ALL ? 0 : 1) + (isDefaultPeriod(period) ? 0 : 1),
                onClearFilters: clearFilters,
              }
            : {
                variant: "no-data",
                title: t.activityEmptyForPeriodTitle,
                description: t.activityEmptyForPeriodDescription,
                action: {
                  label: t.activityEmptyForPeriodAction,
                  onSelect: () => changePeriod({ kind: "preset", id: "30d" }),
                },
              }
        }
        footer={
          activity.hasNextPage ? (
            <div className="flex justify-center p-3">
              <Button
                loading={activity.isFetchingNextPage}
                onClick={() => void activity.fetchNextPage()}
              >
                {t.loadMore}
              </Button>
            </div>
          ) : undefined
        }
      />
    </Section>
  );
}
