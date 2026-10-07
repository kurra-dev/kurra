import { useState, type ReactNode } from "react";

import { Chip } from "@/components/chip-scoped-label";
import { ConfirmDialog } from "@/components/confirm-dialog";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuRowActionsTrigger,
} from "@/components/dropdown-menu";
import { Icon } from "@/components/icon";
import { InlineAlert } from "@/components/inline-alert";
import { StatStrip, StatTile } from "@/components/stat-tile";
import { useToast } from "@/components/toast";

import { APIError } from "../../lib/api";
import { useApiErrorCopy } from "../../lib/api-error-copy";
import { usePauseQueue, useResumeQueue } from "../../lib/queries/jobs";
import type { JobQueue } from "../../lib/types-jobs";
import { activeJobs } from "./job-actions";
import { useJobsMessages } from "./jobs.messages";

export interface QueueStripProps {
  orgID: string;
  orgName: string;
  queues: readonly JobQueue[];
  /** The queue names the list is filtered to. */
  selected: readonly string[];
  /** Pause and resume are offered (deployment scope, org_jobs:write). */
  canControl: boolean;
  onSelect: (queue: string) => void;
}

const PER_STRIP = 4;

/** One tile per queue (a click filters the list to it), and the pause and resume menus under them. */
export function QueueStrip({
  orgID,
  orgName,
  queues,
  selected,
  canControl,
  onSelect,
}: QueueStripProps) {
  const t = useJobsMessages();
  const toast = useToast();
  const apiError = useApiErrorCopy();
  const pause = usePauseQueue(orgID);
  const resume = useResumeQueue(orgID);
  const [pausing, setPausing] = useState<string | null>(null);
  const [error, setError] = useState<ReactNode>(null);

  const strips: JobQueue[][] = [];
  for (let i = 0; i < queues.length; i += PER_STRIP)
    strips.push(queues.slice(i, i + PER_STRIP));

  const reason = (e: unknown) =>
    e instanceof APIError && e.status === 409
      ? t.conflictPause
      : apiError(e).reason;
  const onResume = async (name: string) => {
    try {
      await resume.mutateAsync(name);
      toast.success(t.resumed(name));
    } catch (e) {
      toast.error(`${t.resumeFailed(name)} ${reason(e)}`);
    }
  };

  return (
    <div className="grid gap-2" role="group" aria-label={t.queuesLabel}>
      {strips.map((strip) => (
        <StatStrip key={strip[0]?.name}>
          {strip.map((q) => {
            const note = t.queueNote(q.counts.retryable, q.counts.discarded);
            return (
              <StatTile
                key={q.name}
                asChild
                label={q.name}
                value={activeJobs(q)}
                unit={t.queueActive}
                variant="delta"
                verdict={
                  q.counts.discarded > 0
                    ? "blocked"
                    : q.paused_at
                      ? "quarantined"
                      : undefined
                }
                note={q.paused_at ? `${t.queuePaused}. ${note}` : note}
                data-selected={selected.includes(q.name) ? "" : undefined}
              >
                <button
                  type="button"
                  aria-pressed={selected.includes(q.name)}
                  onClick={() => onSelect(q.name)}
                  className="cursor-pointer text-left focus-ring-inset data-selected:bg-bg-subtle"
                />
              </StatTile>
            );
          })}
        </StatStrip>
      ))}

      {canControl ? (
        <ul className="m-0 flex list-none flex-wrap items-center gap-x-4 gap-y-1 p-0">
          {queues.map((q) => (
            <li key={q.name} className="flex items-center gap-1">
              <span className="font-mono text-small text-fg-muted">
                {q.name}
              </span>
              <DropdownMenu>
                <DropdownMenuRowActionsTrigger rowName={q.name} />
                <DropdownMenuContent align="start">
                  {q.paused_at ? (
                    <DropdownMenuItem
                      icon={<Icon name="retry" size={16} />}
                      onSelect={() => void onResume(q.name)}
                    >
                      {t.resumeAction}
                    </DropdownMenuItem>
                  ) : (
                    <DropdownMenuItem
                      icon={<Icon name="clock" size={16} />}
                      onSelect={() => {
                        setError(null);
                        setPausing(q.name);
                      }}
                    >
                      {t.pauseAction}
                    </DropdownMenuItem>
                  )}
                </DropdownMenuContent>
              </DropdownMenu>
            </li>
          ))}
        </ul>
      ) : null}

      {pausing ? (
        <ConfirmDialog
          open
          onOpenChange={(open) => {
            if (!open) setPausing(null);
          }}
          title={t.pauseTitle(pausing)}
          scope={<Chip>{t.scope(orgName)}</Chip>}
          effect={t.pauseEffect}
          consequences={[
            t.pauseConsequenceRunning,
            t.pauseConsequenceWaiting,
            t.recordedInAudit,
          ]}
          confirmLabel={t.pauseConfirm}
          target={{ kind: "single", name: pausing }}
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
          onError={(e) => setError(`${t.pauseFailed(pausing)} ${reason(e)}`)}
          onConfirm={async () => {
            await pause.mutateAsync(pausing);
            toast.success(t.paused(pausing));
            setPausing(null);
          }}
        />
      ) : null}
    </div>
  );
}
