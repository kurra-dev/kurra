import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useLayoutEffect, useRef } from "react";

import { Banner } from "@/components/banner";
import { resolveZone } from "@/components/datetime-picker";
import { EmptyState } from "@/components/empty-state";
import { Icon } from "@/components/icon";
import {
  PageHeader,
  PageHeaderDescription,
  PageHeaderTitle,
} from "@/components/page-header";
import { Pagination, usePageSize } from "@/components/pagination";
import { Table } from "@/components/table";
import {
  Toolbar,
  ToolbarAction,
  ToolbarFilter,
  type AppliedFilter,
} from "@/components/toolbar";
import { useAnnounce } from "@/hooks";

import { APIError } from "../../lib/api";
import { useApiErrorCopy } from "../../lib/api-error-copy";
import { useAuth } from "../../lib/auth";
import { useOrgTenantList } from "../../lib/queries/activity";
import {
  jobKeys,
  useJobKinds,
  useJobQueues,
  useJobs,
} from "../../lib/queries/jobs";
import { useTimeZonePreference } from "../../lib/use-time-zone";
import { JOB_STATES } from "../../lib/types-jobs";
import { usePageTrail } from "../activity/activity-state";
import { FilterMulti } from "../activity/filters";
import { useJobColumns } from "./columns";
import { JobDrawer } from "./job-drawer";
import {
  JOBS_TABLE_ID,
  appliedFilterCount,
  joinList,
  resolveJobFilters,
  setSignature,
  type JobsSearch,
} from "./jobs-state";
import { jobStateLabel, useJobsMessages } from "./jobs.messages";
import { PeriodicJobs } from "./periodic-jobs";
import { QueueStrip } from "./queue-strip";

export interface JobsProps {
  /** The URL's params: filters, `after`, `limit` and the open job. */
  search: JobsSearch;
  /** Merge these into the URL (a key set to undefined is removed). The route pushes, so Back undoes a change. */
  onSearchChange: (patch: Partial<JobsSearch>) => void;
}

const asList = (v: unknown): string[] =>
  Array.isArray(v) ? [...v] : typeof v === "string" && v ? [v] : [];

const option = (value: string) => ({ value, label: value });

/**
 * Organization > Background jobs: the queues, the periodic jobs and every job as one ledger, with a drawer for one job.
 * Plain props, not the router, so it tests without one; routes/_authenticated.organization.jobs.tsx supplies them.
 * See ./README.md.
 */
export function Jobs({ search, onSearchChange }: JobsProps) {
  const t = useJobsMessages();
  const apiError = useApiErrorCopy();
  const { me } = useAuth();
  const orgID = me.organization.id;
  const orgName = me.organization.name;
  const announce = useAnnounce();
  const queryClient = useQueryClient();
  const [zone] = useTimeZonePreference();
  const iana = resolveZone(zone);
  const columns = useJobColumns(iana, (j) => onSearchChange({ job: j.id }));

  useLayoutEffect(() => {
    const previous = document.title;
    document.title = t.documentTitle;
    return () => {
      document.title = previous;
    };
  }, [t.documentTitle]);

  const canRead = me.permissions.includes("org_jobs:read");
  const canWrite = me.permissions.includes("org_jobs:write");
  const filters = resolveJobFilters(search);
  const applied = appliedFilterCount(search);
  const { pageSize, onPageSizeChange } = usePageSize({
    tableId: JOBS_TABLE_ID,
    personId: me.user_id,
    urlValue: search.limit === undefined ? undefined : String(search.limit),
  });
  const trail = usePageTrail(
    search.after,
    setSignature(search, pageSize),
    pageSize,
  );

  const jobs = useJobs(orgID, filters, search.after, pageSize, canRead);
  const queues = useJobQueues(orgID, canRead);
  const kinds = useJobKinds(orgID, canRead);
  const tenants = useOrgTenantList(
    orgID,
    canRead && me.permissions.includes("org_tenants:read"),
  );

  const forbidden =
    !canRead ||
    [jobs.error, queues.error].some(
      (e) => e instanceof APIError && e.status === 403,
    );
  const scope = jobs.data?.meta.scope ?? queues.data?.meta.scope;
  const deployment = scope === "deployment";
  const queueList = queues.data?.data ?? [];
  const tenantNames = new Map((tenants.data ?? []).map((x) => [x.id, x.name]));

  const status = jobs.isError ? "error" : jobs.isPending ? "loading" : "ready";
  const refreshing = jobs.isPlaceholderData;
  const rows = jobs.data?.data ?? [];
  const meta = jobs.data?.meta;
  const next =
    meta?.has_more && meta.next_cursor ? { cursor: meta.next_cursor } : null;
  const showPagination =
    rows.length > 0 && (trail.previous !== null || next !== null);

  // Announce the count once per distinct page; zero is announced by the empty state itself.
  const lastAnnounced = useRef<unknown>(null);
  useEffect(() => {
    if (!jobs.data || jobs.isPlaceholderData) return;
    if (lastAnnounced.current === jobs.data) return;
    lastAnnounced.current = jobs.data;
    if (jobs.data.data.length === 0) return;
    announce(
      t.resultAnnouncement(jobs.data.data.length, jobs.data.meta.has_more),
      { politeness: "polite", key: "jobs:count" },
    );
  });

  // Every change of a filter or the page size starts again from the first page.
  const change = (patch: Partial<JobsSearch>) =>
    onSearchChange({ ...patch, after: undefined });
  const listChange = (key: "queue" | "state" | "kind") => (v: unknown) =>
    change({ [key]: joinList(asList(v)) });
  const clearAll = () =>
    change({ queue: undefined, state: undefined, kind: undefined });
  const refresh = () => {
    void queryClient.invalidateQueries({ queryKey: jobKeys.prefix(orgID) });
    if (search.after) onSearchChange({ after: undefined });
  };
  const toggleQueue = (name: string) =>
    change({
      queue: joinList(
        filters.queue.includes(name)
          ? filters.queue.filter((x) => x !== name)
          : [...filters.queue, name],
      ),
    });

  const queueOptions = [
    ...new Set([...queueList.map((q) => q.name), ...filters.queue]),
  ].map(option);
  const stateOptions = JOB_STATES.map((s) => ({
    value: s,
    label: jobStateLabel(s),
  }));
  const kindOptions = [
    ...new Set([
      ...(kinds.data?.data ?? []).map((k) => k.kind),
      ...filters.kind,
    ]),
  ].map(option);

  const chips: AppliedFilter[] = [];
  for (const v of filters.queue)
    chips.push({
      id: `queue:${v}`,
      label: t.chip(t.filterQueue, v),
      onRemove: () =>
        change({ queue: joinList(filters.queue.filter((x) => x !== v)) }),
    });
  for (const v of filters.state)
    chips.push({
      id: `state:${v}`,
      label: t.chip(t.filterState, jobStateLabel(v)),
      onRemove: () =>
        change({ state: joinList(filters.state.filter((x) => x !== v)) }),
    });
  for (const v of filters.kind)
    chips.push({
      id: `kind:${v}`,
      label: t.chip(t.filterKind, v),
      onRemove: () =>
        change({ kind: joinList(filters.kind.filter((x) => x !== v)) }),
    });

  const resultsRef = useRef<HTMLDivElement>(null);

  return (
    <div data-slot="jobs" className="flex min-w-0 flex-col gap-4">
      <PageHeader variant="list" routeKey={t.routeKey}>
        <PageHeaderTitle>{t.pageTitle}</PageHeaderTitle>
        <PageHeaderDescription>{t.description}</PageHeaderDescription>
      </PageHeader>

      {forbidden ? (
        <EmptyState
          variant="no-permission"
          level={2}
          title={t.noPermissionTitle}
          description={t.noPermissionDescription}
        />
      ) : (
        <>
          {scope === "organization" ? (
            <Banner tone="info" scope={orgName}>
              {t.scopeNotice}
            </Banner>
          ) : null}

          <Toolbar
            aria-label={t.filtersLabel}
            density="compact"
            sticky
            status={status === "loading" ? "loading" : "ready"}
            applied={chips}
            onClearAll={clearAll}
          >
            <ToolbarFilter
              id="queue"
              priority={1}
              label={t.filterQueue}
              value={filters.queue}
              onValueChange={listChange("queue")}
            >
              {({ value, onValueChange }) => (
                <FilterMulti
                  label={t.filterQueue}
                  options={queueOptions}
                  value={asList(value)}
                  onValueChange={onValueChange}
                />
              )}
            </ToolbarFilter>
            <ToolbarFilter
              id="state"
              priority={2}
              label={t.filterState}
              value={filters.state}
              onValueChange={listChange("state")}
            >
              {({ value, onValueChange }) => (
                <FilterMulti
                  label={t.filterState}
                  options={stateOptions}
                  value={asList(value)}
                  onValueChange={onValueChange}
                />
              )}
            </ToolbarFilter>
            <ToolbarFilter
              id="kind"
              priority={3}
              label={t.filterKind}
              value={filters.kind}
              onValueChange={listChange("kind")}
            >
              {({ value, onValueChange }) => (
                <FilterMulti
                  label={t.filterKind}
                  options={kindOptions}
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
                onSelect: refresh,
              }}
            />
          </Toolbar>

          {queueList.length > 0 ? (
            <QueueStrip
              orgID={orgID}
              orgName={orgName}
              queues={queueList}
              selected={filters.queue}
              canControl={deployment && canWrite}
              onSelect={toggleQueue}
            />
          ) : null}

          {deployment ? (
            <PeriodicJobs
              orgID={orgID}
              orgName={orgName}
              canWrite={canWrite}
              zone={iana}
              onOpenJob={(id) => onSearchChange({ job: id })}
            />
          ) : null}

          <h2 className="sr-only">{t.resultsHeading}</h2>
          <div ref={resultsRef} tabIndex={-1} className="min-w-0 outline-none">
            <Table
              variant="ledger"
              aria-label={t.tableLabel}
              columns={columns}
              rows={rows}
              getRowLabel={(j) =>
                t.rowLabel(j.kind, j.id, jobStateLabel(j.state))
              }
              onRowActivate={(j) => onSearchChange({ job: j.id })}
              {...(status === "error"
                ? {
                    status,
                    error: {
                      message: (
                        <>
                          <span className="block text-body-strong">
                            {t.errorTitle}
                          </span>
                          <span className="block">
                            {apiError(jobs.error).reason}
                          </span>
                        </>
                      ),
                      onRetry: () => void jobs.refetch(),
                    },
                  }
                : { status })}
              refreshing={refreshing}
              pageSize={pageSize}
              virtualize={false}
              empty={
                applied > 0
                  ? {
                      variant: "no-match",
                      title: t.noMatchTitle,
                      activeFilterCount: applied,
                      onClearFilters: clearAll,
                    }
                  : {
                      variant: "no-data",
                      title: t.emptyTitle,
                      description: t.emptyDescription,
                    }
              }
              footer={
                showPagination ? (
                  <Pagination
                    aria-label={t.rangeLabel}
                    cursor={search.after ?? null}
                    onCursorChange={(cursor) => {
                      if (cursor !== null && cursor === next?.cursor)
                        trail.advance(cursor);
                      onSearchChange({ after: cursor ?? undefined });
                    }}
                    previous={trail.previous}
                    next={next}
                    pageSize={pageSize}
                    onPageSizeChange={(size) => {
                      onPageSizeChange(size);
                      change({ limit: size });
                    }}
                    range={
                      trail.firstRow === undefined
                        ? undefined
                        : {
                            from: trail.firstRow,
                            to: trail.firstRow + rows.length - 1,
                          }
                    }
                    status={refreshing ? "loading" : "ready"}
                    resultsTarget={resultsRef}
                  />
                ) : undefined
              }
            />
          </div>

          {search.job ? (
            <JobDrawer
              orgID={orgID}
              orgName={orgName}
              jobID={search.job}
              canWrite={canWrite}
              tenantNames={tenantNames}
              zone={iana}
              onClose={() => onSearchChange({ job: undefined })}
            />
          ) : null}
        </>
      )}
    </div>
  );
}
