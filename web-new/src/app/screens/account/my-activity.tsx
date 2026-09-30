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

import { useMyActivity } from "../../lib/queries/account";
import { Timestamp } from "../../lib/timestamp";
import type { MyActivityEvent } from "../../lib/types-account";
import { formatAuditAction } from "../activity/format";
import { accountMessages as t } from "./account.messages";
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
export function MyActivitySection({ zone }: { zone: string }) {
  const announce = useAnnounce();
  const [action, setAction] = useState(ALL);
  const activity = useMyActivity(action === ALL ? undefined : action);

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
      cell: (r) => <Timestamp iso={r.event.created_at} timeZone={zone} />,
    },
    {
      id: "action",
      header: t.colAction,
      priority: 1,
      identity: true,
      minWidth: 180,
      cell: (r) => formatAuditAction(r.event.action),
    },
    {
      id: "resource",
      header: t.colResource,
      priority: 2,
      mono: true,
      minWidth: 160,
      cell: (r) => r.event.artifact,
    },
    {
      id: "tenant",
      header: t.colActivityTenant,
      priority: 2,
      minWidth: 120,
      cell: (r) => r.event.tenant_name,
    },
    {
      id: "details",
      header: t.colDetails,
      priority: 3,
      mono: true,
      minWidth: 200,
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
  }, [pages, activity.data, announce]);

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
        rows={rows}
        getRowLabel={(r) => formatAuditAction(r.event.action)}
        {...(status === "error"
          ? {
              status,
              error: {
                message: t.activityError,
                onRetry: () => void activity.refetch(),
              },
            }
          : { status })}
        refreshing={
          activity.isFetching &&
          !activity.isFetchingNextPage &&
          !activity.isPending
        }
        virtualize={false}
        toolbar={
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
        }
        empty={
          action === ALL
            ? {
                variant: "no-data",
                title: t.activityEmptyTitle,
                description: t.activityEmptyDescription,
              }
            : {
                variant: "no-match",
                title: t.activityNoMatchTitle,
                activeFilterCount: 1,
                onClearFilters: () => setAction(ALL),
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
