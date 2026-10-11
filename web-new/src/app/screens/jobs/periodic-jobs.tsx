import { useMemo, useState, type ReactNode } from "react";

import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
import { ConfirmDialog } from "@/components/confirm-dialog";
import { InlineAlert } from "@/components/inline-alert";
import { Link } from "@/components/link";
import { Table, type TableColumn } from "@/components/table";
import { useToast } from "@/components/toast";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/tooltip";
import { EMPTY_VALUE } from "@/hooks";

import { useApiErrorCopy } from "../../lib/api-error-copy";
import { usePeriodicJobs, useRunPeriodicJob } from "../../lib/queries/jobs";
import { Timestamp } from "../../lib/timestamp";
import type { PeriodicJob } from "../../lib/types-jobs";
import { JobStatePill } from "./job-state-pill";
import { useJobsMessages } from "./jobs.messages";

export interface PeriodicJobsProps {
  orgID: string;
  orgName: string;
  /** Holds org_jobs:write: Run now shows. */
  canWrite: boolean;
  zone: string;
  /** Open the drawer of the job a periodic job last ran as. */
  onOpenJob: (id: string) => void;
}

type Row = PeriodicJob & { id: string };

/** The jobs kurra runs on a schedule: when each last ran, how it went, when it is due next, and a way to run it now. */
export function PeriodicJobs({
  orgID,
  orgName,
  canWrite,
  zone,
  onOpenJob,
}: PeriodicJobsProps) {
  const t = useJobsMessages();
  const apiError = useApiErrorCopy();
  const toast = useToast();
  const periodic = usePeriodicJobs(orgID);
  const run = useRunPeriodicJob(orgID);
  const [running, setRunning] = useState<string | null>(null);
  const [error, setError] = useState<ReactNode>(null);

  const rows = useMemo<Row[]>(
    () => (periodic.data?.data ?? []).map((p) => ({ ...p, id: p.kind })),
    [periodic.data],
  );

  const columns = useMemo<readonly TableColumn<Row>[]>(
    () => [
      {
        id: "kind",
        header: t.periodicColKind,
        priority: 1,
        identity: true,
        mono: true,
        minWidth: 180,
        sortable: true,
        sortValue: (r) => r.kind,
        cell: (r) => r.kind,
      },
      {
        id: "queue",
        header: t.periodicColQueue,
        priority: 2,
        mono: true,
        minWidth: 100,
        sortable: true,
        sortValue: (r) => r.queue,
        cell: (r) => r.queue,
      },
      {
        id: "interval",
        header: t.periodicColInterval,
        priority: 2,
        minWidth: 120,
        sortable: true,
        sortValue: (r) => r.interval_seconds,
        cell: (r) => t.intervalText(r.interval_seconds),
      },
      {
        id: "last",
        header: t.periodicColLast,
        priority: 1,
        minWidth: 260,
        sortable: true,
        // The time of the last run; a job that never ran has none and sorts last.
        sortValue: (r) => {
          const job = r.last_job;
          return job ? new Date(job.finalized_at ?? job.created_at) : null;
        },
        cell: (r) => {
          const job = r.last_job;
          if (!job) return <span className="text-fg-muted">{t.neverRun}</span>;
          const jobId = job.id;
          return (
            <span className="flex min-w-0 items-center gap-2">
              <JobStatePill state={job.state} />
              <Timestamp
                iso={job.finalized_at ?? job.created_at}
                timeZone={zone}
              />
              <Link asChild>
                <button
                  type="button"
                  aria-label={t.lastRunLabel(r.kind)}
                  onClick={() => onOpenJob(jobId)}
                >
                  {t.openRun}
                </button>
              </Link>
            </span>
          );
        },
      },
      {
        id: "next",
        header: t.periodicColNext,
        priority: 2,
        minWidth: 200,
        sortable: true,
        sortValue: (r) => (r.next_run_at ? new Date(r.next_run_at) : null),
        cell: (r) =>
          r.next_run_at ? (
            <Tooltip>
              <TooltipTrigger>
                <span className="inline-flex">
                  <Timestamp iso={r.next_run_at} timeZone={zone} />
                </span>
              </TooltipTrigger>
              <TooltipContent>{t.estimated}</TooltipContent>
            </Tooltip>
          ) : (
            EMPTY_VALUE
          ),
      },
      ...(canWrite
        ? [
            {
              id: "actions",
              header: t.periodicColActions,
              kind: "actions" as const,
              priority: 1 as const,
              width: 120,
              cell: (r: Row) => (
                <Button
                  aria-haspopup="dialog"
                  aria-label={t.runNowLabel(r.kind)}
                  onClick={() => {
                    setError(null);
                    setRunning(r.kind);
                  }}
                >
                  {t.runNowAction}
                </Button>
              ),
            },
          ]
        : []),
    ],
    [t, zone, canWrite, onOpenJob],
  );

  const status = periodic.isError
    ? "error"
    : periodic.isPending
      ? "loading"
      : "ready";
  if (status === "ready" && rows.length === 0) return null;

  return (
    <section
      data-slot="periodic-jobs"
      aria-labelledby="periodic-jobs-heading"
      className="grid gap-2"
    >
      <div className="grid gap-1">
        <h2 id="periodic-jobs-heading" className="text-body-strong">
          {t.periodicHeading}
        </h2>
        <p className="m-0 text-small text-fg-muted">{t.periodicDescription}</p>
      </div>
      {status === "error" ? (
        <InlineAlert
          tone="error"
          title={t.periodicErrorTitle}
          action={{
            label: t.retryAction,
            onClick: () => void periodic.refetch(),
          }}
        >
          {apiError(periodic.error).reason}
        </InlineAlert>
      ) : (
        <Table
          variant="ledger"
          aria-label={t.periodicLabel}
          columns={columns}
          rows={rows}
          clientSort
          getRowLabel={(r) => r.kind}
          status={status}
          skeletonRows={3}
          virtualize={false}
          refreshing={periodic.isFetching && !periodic.isPending}
        />
      )}

      {running ? (
        <ConfirmDialog
          open
          onOpenChange={(open) => {
            if (!open) setRunning(null);
          }}
          title={t.runNowTitle(running)}
          scope={<Chip>{t.scope(orgName)}</Chip>}
          effect={t.runNowEffect}
          consequences={[t.recordedInAudit]}
          confirmLabel={t.runNowConfirm}
          target={{ kind: "single", name: running }}
          impact={{
            tenantCount: 1,
            cachedItemCount: 0,
            credentialLastUsedAt: null,
          }}
          error={
            error ? (
              <InlineAlert tone="error" insertion="dynamic">
                {error}
              </InlineAlert>
            ) : null
          }
          onError={(e) =>
            setError(`${t.runNowFailed(running)} ${apiError(e).reason}`)
          }
          onConfirm={async () => {
            await run.mutateAsync(running);
            toast.success(t.ranNow(running));
            setRunning(null);
          }}
        />
      ) : null}
    </section>
  );
}
