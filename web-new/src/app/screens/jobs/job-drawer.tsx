import { useState, type ReactNode } from "react";

import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
import { CodeBlock } from "@/components/code-block";
import { ConfirmDialog } from "@/components/confirm-dialog";
import {
  DescriptionList,
  DescriptionListItem,
} from "@/components/description-list";
import {
  Drawer,
  DrawerBody,
  DrawerContent,
  DrawerDescription,
  DrawerFooter,
  DrawerHeader,
  DrawerTitle,
} from "@/components/drawer";
import { InlineAlert } from "@/components/inline-alert";
import { Skeleton } from "@/components/skeleton";
import { Timeline, type TimelineEvent } from "@/components/timeline";
import { useToast } from "@/components/toast";
import { EMPTY_VALUE } from "@/hooks";

import { APIError } from "../../lib/api";
import { useApiErrorCopy } from "../../lib/api-error-copy";
import { useCancelJob, useJob, useRetryJob } from "../../lib/queries/jobs";
import { Timestamp } from "../../lib/timestamp";
import type { Job } from "../../lib/types-jobs";
import { cancelBlock, retryBlock } from "./job-actions";
import { JobStatePill } from "./job-state-pill";
import { useJobsMessages } from "./jobs.messages";

export interface JobDrawerProps {
  orgID: string;
  orgName: string;
  jobID: string;
  /** Holds org_jobs:write: Retry and Cancel show. */
  canWrite: boolean;
  /** Tenant id to name. */
  tenantNames: ReadonlyMap<string, string>;
  zone: string;
  onClose: () => void;
}

type Pending = "retry" | "cancel" | null;

const firstLine = (text: string) => text.split("\n", 1)[0] ?? text;

/** One job in a drawer beside the list: what it is, how it ran and why it failed, with Retry and Cancel. */
export function JobDrawer({
  orgID,
  orgName,
  jobID,
  canWrite,
  tenantNames,
  zone,
  onClose,
}: JobDrawerProps) {
  const t = useJobsMessages();
  const apiError = useApiErrorCopy();
  const toast = useToast();
  const job = useJob(orgID, jobID);
  const retry = useRetryJob(orgID);
  const cancel = useCancelJob(orgID);
  const [pending, setPending] = useState<Pending>(null);
  const [error, setError] = useState<ReactNode>(null);
  const data = job.data;

  const close = () => {
    setPending(null);
    setError(null);
  };
  const fail = (title: string, conflict: string) => (e: unknown) =>
    setError(
      <>
        {title}{" "}
        {e instanceof APIError && e.status === 409
          ? conflict
          : apiError(e).reason}
      </>,
    );

  const gone = job.error instanceof APIError && job.error.status === 404;
  const title = data ? t.drawerTitle(data.kind, data.id) : t.pageTitle;

  return (
    <>
      <Drawer
        variant="inspector"
        open
        onOpenChange={(open) => {
          if (!open) onClose();
        }}
      >
        <DrawerContent data-slot="job-drawer" dismissOnOutsidePress>
          <DrawerHeader scope={<Chip>{t.scope(orgName)}</Chip>}>
            <DrawerTitle>{title}</DrawerTitle>
            <DrawerDescription>{t.drawerDescription}</DrawerDescription>
            {data ? <JobStatePill state={data.state} /> : null}
          </DrawerHeader>
          <DrawerBody>
            {job.isPending ? (
              <div
                role="status"
                aria-label={t.drawerLoading}
                className="grid gap-2"
              >
                <Skeleton style={{ width: "60%" }} />
                <Skeleton style={{ width: "80%" }} />
                <Skeleton style={{ width: "40%" }} />
              </div>
            ) : job.isError ? (
              <InlineAlert
                tone="error"
                title={t.drawerErrorTitle}
                insertion="dynamic"
                action={
                  gone
                    ? undefined
                    : {
                        label: t.retryAction,
                        onClick: () => void job.refetch(),
                      }
                }
              >
                {gone ? t.drawerGone : apiError(job.error).reason}
              </InlineAlert>
            ) : data ? (
              <JobDetail job={data} tenantNames={tenantNames} zone={zone} />
            ) : null}
          </DrawerBody>
          {canWrite && data ? (
            <DrawerFooter>
              <Button
                variant="danger"
                aria-haspopup="dialog"
                onClick={() => setPending("cancel")}
                {...reasonOf(cancelBlock(data) && t.cancelBlockedFinished)}
              >
                {t.cancelJobAction}
              </Button>
              <Button
                aria-haspopup="dialog"
                onClick={() => setPending("retry")}
                {...reasonOf(retryBlock(data) && t.retryBlockedInFlight)}
              >
                {t.retryJobAction}
              </Button>
            </DrawerFooter>
          ) : null}
        </DrawerContent>
      </Drawer>

      {data && pending === "retry" ? (
        <ConfirmDialog
          open
          onOpenChange={(open) => {
            if (!open) close();
          }}
          title={t.retryTitle(data.kind, data.id)}
          scope={<Chip>{t.scope(orgName)}</Chip>}
          effect={t.retryEffect}
          consequences={[t.recordedInAudit]}
          confirmLabel={t.retryConfirm}
          target={{ kind: "single", name: `${data.kind} #${data.id}` }}
          impact={NO_IMPACT}
          error={alertOf(error)}
          onError={fail(t.retryFailed, t.conflictRetry)}
          onConfirm={async () => {
            await retry.mutateAsync(data.id);
            toast.success(t.retried(data.kind, data.id));
            close();
          }}
        />
      ) : null}
      {data && pending === "cancel" ? (
        <ConfirmDialog
          open
          onOpenChange={(open) => {
            if (!open) close();
          }}
          title={t.cancelTitle(data.kind, data.id)}
          scope={<Chip>{t.scope(orgName)}</Chip>}
          effect={t.cancelEffect}
          consequences={[t.recordedInAudit]}
          confirmLabel={t.cancelConfirm}
          target={{ kind: "single", name: `${data.kind} #${data.id}` }}
          impact={NO_IMPACT}
          error={alertOf(error)}
          onError={fail(t.cancelFailed, t.conflictCancel)}
          onConfirm={async () => {
            await cancel.mutateAsync(data.id);
            toast.success(t.cancelled(data.kind, data.id));
            close();
          }}
        />
      ) : null}
    </>
  );
}

const NO_IMPACT = {
  tenantCount: 1,
  cachedItemCount: 0,
  credentialLastUsedAt: null,
} as const;

/** `unavailable` props for a button, or none when the action is allowed. */
function reasonOf(reason: string | null | "" | undefined | false) {
  return reason ? { unavailable: { reason } } : {};
}

function alertOf(error: ReactNode) {
  return error ? (
    <InlineAlert tone="error" insertion="dynamic">
      {error}
    </InlineAlert>
  ) : null;
}

function JobDetail({
  job,
  tenantNames,
  zone,
}: {
  job: Job;
  tenantNames: ReadonlyMap<string, string>;
  zone: string;
}) {
  const t = useJobsMessages();
  const stamp = (iso: string | undefined) => (
    <Timestamp iso={iso} timeZone={zone} />
  );
  const events: TimelineEvent[] = [...(job.errors ?? [])]
    .sort((a, b) =>
      a.at < b.at ? 1 : a.at > b.at ? -1 : b.attempt - a.attempt,
    )
    .map((e) => ({
      id: `${e.attempt}|${e.at}`,
      time: e.at,
      actor: { kind: "system", name: t.errorAttempt(e.attempt) },
      verb: t.errorVerb,
      object: firstLine(e.error),
      icon: "warning",
      details: (
        <div className="grid gap-2">
          <div className="flex min-w-0 items-baseline gap-2">
            <span className="text-fg-muted">{t.errorTime}</span>
            {stamp(e.at)}
          </div>
          <div className="font-mono wrap-anywhere whitespace-pre-wrap">
            {e.error}
          </div>
          {e.trace ? (
            <CodeBlock
              label={t.traceLabel(e.attempt)}
              code={e.trace}
              language="text"
              lineNumbers="off"
            />
          ) : null}
        </div>
      ),
    }));

  return (
    <div className="grid gap-6">
      <DescriptionList variant="stacked">
        <DescriptionListItem
          term={t.colId}
          mono
          copy={{ value: job.id, label: t.copyId }}
        >
          {job.id}
        </DescriptionListItem>
        <DescriptionListItem term={t.factQueue} mono>
          {job.queue}
        </DescriptionListItem>
        <DescriptionListItem term={t.factState}>
          <JobStatePill state={job.state} />
        </DescriptionListItem>
        <DescriptionListItem term={t.factAttempts}>
          {t.attempts(job.attempt, job.max_attempts)}
        </DescriptionListItem>
        <DescriptionListItem term={t.factPriority}>
          {job.priority}
        </DescriptionListItem>
        {job.tenant_id ? (
          <DescriptionListItem term={t.factTenant}>
            {tenantNames.get(job.tenant_id) ?? job.tenant_id}
          </DescriptionListItem>
        ) : null}
        <DescriptionListItem term={t.factTags}>
          {job.tags && job.tags.length > 0 ? (
            <span className="flex flex-wrap gap-1">
              {job.tags.map((tag) => (
                <Chip key={tag}>{tag}</Chip>
              ))}
            </span>
          ) : (
            <span className="text-fg-muted">{t.none}</span>
          )}
        </DescriptionListItem>
        <DescriptionListItem term={t.factCreated}>
          {stamp(job.created_at)}
        </DescriptionListItem>
        <DescriptionListItem term={t.factScheduled}>
          {stamp(job.scheduled_at)}
        </DescriptionListItem>
        <DescriptionListItem term={t.factAttempted}>
          {stamp(job.attempted_at)}
        </DescriptionListItem>
        <DescriptionListItem term={t.factFinalized}>
          {stamp(job.finalized_at)}
        </DescriptionListItem>
        <DescriptionListItem term={t.factAttemptedBy} mono>
          {job.attempted_by && job.attempted_by.length > 0
            ? job.attempted_by.join(", ")
            : EMPTY_VALUE}
        </DescriptionListItem>
      </DescriptionList>

      <section aria-labelledby="job-args" className="grid gap-2">
        <h3 id="job-args" className="text-body-strong">
          {t.argsHeading}
        </h3>
        <CodeBlock
          label={t.argsLabel}
          code={JSON.stringify(job.args ?? {}, null, 2)}
          language="json"
          lineNumbers="off"
        />
      </section>

      <section aria-labelledby="job-errors" className="grid gap-2">
        <h3 id="job-errors" className="text-body-strong">
          {t.errorsHeading}
        </h3>
        <Timeline
          aria-label={t.errorsLabel}
          events={events}
          empty={<span className="text-fg-muted">{t.noErrors}</span>}
        />
      </section>
    </div>
  );
}
