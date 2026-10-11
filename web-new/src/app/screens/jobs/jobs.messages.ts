import { useMemo } from "react";
import { i18n } from "@lingui/core";
import { msg, plural } from "@lingui/core/macro";
import { useLingui } from "@lingui/react/macro";

import type { Labeled } from "../../lib/api-types";
import type { JobState } from "../../lib/types-jobs";

const STATE_LABELS: Labeled<JobState, ReturnType<typeof msg>> = {
  pending: msg({
    id: "jobs.state-pending",
    message: "Pending",
    comment:
      "State of a background job: it exists but is not yet scheduled to run.",
  }),
  scheduled: msg({
    id: "jobs.state-scheduled",
    message: "Scheduled",
    comment: "State of a background job: it will run at a later time.",
  }),
  available: msg({
    id: "jobs.state-available",
    message: "Available",
    comment:
      "State of a background job: it is ready and waiting for a worker to pick it up.",
  }),
  running: msg({
    id: "jobs.state-running",
    message: "Running",
    comment: "State of a background job: a worker is running it now.",
  }),
  retryable: msg({
    id: "jobs.state-retryable",
    message: "Retrying",
    comment:
      "State of a background job: its last attempt failed and it will be tried again.",
  }),
  completed: msg({
    id: "jobs.state-completed",
    message: "Completed",
    comment: "State of a background job: it finished successfully.",
  }),
  cancelled: msg({
    id: "jobs.state-cancelled",
    message: "Cancelled",
    comment: "State of a background job: it was cancelled before it finished.",
  }),
  discarded: msg({
    id: "jobs.state-discarded",
    message: "Discarded",
    comment:
      "State of a background job: it failed too many times and will not be tried again.",
  }),
};

/** The state's word in the active language; a state this app has no name for shows as it is. */
export function jobStateLabel(state: string): string {
  const label = (
    STATE_LABELS as Readonly<Record<string, ReturnType<typeof msg> | undefined>>
  )[state];
  return label ? i18n._(label) : state;
}

export function useJobsMessages() {
  const { t } = useLingui();
  return useMemo(
    () => ({
      pageTitle: t({
        id: "jobs.page-title",
        message: "Background jobs",
        comment: "Heading of the organization background jobs page.",
      }),
      documentTitle: t({
        id: "jobs.document-title",
        message: "Background jobs | kurra",
        comment: "Browser tab title of the organization background jobs page.",
      }),
      routeKey: "organization/jobs",
      description: t({
        id: "jobs.description",
        message:
          "The work kurra does in the background, such as syncing advisories and cleaning up caches. See what ran, what failed and when the next run is due.",
        comment: "Description under the heading of the background jobs page.",
      }),
      refreshAction: t({
        id: "jobs.refresh-action",
        message: "Refresh",
        comment:
          "Button above the jobs list that loads the queues, periodic jobs and jobs again. Verb.",
      }),
      scopeNotice: t({
        id: "jobs.scope-notice",
        message:
          "Organizations share this deployment, so only jobs that belong to your organization's tenants are shown. System jobs and queue controls are hidden.",
        comment:
          "Notice shown when the jobs list is limited to the organization's own tenants.",
      }),

      // Queues
      queuesHeading: t({
        id: "jobs.queues-heading",
        message: "Queues",
        comment:
          "Heading of the row of tiles that shows each background job queue.",
      }),
      queuesLabel: t({
        id: "jobs.queues-label",
        message: "Job queues",
        comment: "Accessible name of the group of queue tiles.",
      }),
      queueActive: t({
        id: "jobs.queue-active",
        message: "active",
        comment:
          "Unit beside the number on a queue tile: jobs that are running or ready to run.",
      }),
      queueNote: (retrying: number, discarded: number) =>
        t({
          id: "jobs.queue-note",
          message: `${{ retrying }} retrying, ${{ discarded }} discarded`,
          comment:
            "Line on a queue tile. The first number is jobs waiting to be retried, the second jobs that failed for good.",
        }),
      queuePaused: t({
        id: "jobs.queue-paused",
        message: "Paused",
        comment: "Marker on a queue tile: workers are not taking jobs from it.",
      }),
      pauseAction: t({
        id: "jobs.pause-action",
        message: "Pause queue",
        comment: "Menu item that stops workers taking jobs from a queue. Verb.",
      }),
      resumeAction: t({
        id: "jobs.resume-action",
        message: "Resume queue",
        comment:
          "Menu item that lets workers take jobs from a paused queue again. Verb.",
      }),
      pauseTitle: (name: string) =>
        t({
          id: "jobs.pause-title",
          message: `Pause the ${{ name }} queue?`,
          comment:
            "Title of the confirmation for pausing a queue. The placeholder is the queue name.",
        }),
      pauseEffect: t({
        id: "jobs.pause-effect",
        message:
          "Workers stop taking jobs from this queue. This affects every job on the queue, for every organization on this deployment.",
        comment: "Effect line of the confirmation for pausing a queue.",
      }),
      pauseConsequenceRunning: t({
        id: "jobs.pause-consequence-running",
        message: "Jobs that are already running finish.",
        comment: "Consequence listed in the confirmation for pausing a queue.",
      }),
      pauseConsequenceWaiting: t({
        id: "jobs.pause-consequence-waiting",
        message: "New and waiting jobs stay in the queue until you resume it.",
        comment: "Consequence listed in the confirmation for pausing a queue.",
      }),
      pauseConfirm: t({
        id: "jobs.pause-confirm",
        message: "Pause queue",
        comment: "Button that confirms pausing a queue. Verb.",
      }),
      paused: (name: string) =>
        t({
          id: "jobs.paused",
          message: `Paused the ${{ name }} queue`,
          comment:
            "Notification after a queue was paused. The placeholder is the queue name.",
        }),
      resumed: (name: string) =>
        t({
          id: "jobs.resumed",
          message: `Resumed the ${{ name }} queue`,
          comment:
            "Notification after a queue was resumed. The placeholder is the queue name.",
        }),
      pauseFailed: (name: string) =>
        t({
          id: "jobs.pause-failed",
          message: `Couldn't pause the ${{ name }} queue.`,
          comment:
            "Error after pausing a queue failed. The placeholder is the queue name.",
        }),
      resumeFailed: (name: string) =>
        t({
          id: "jobs.resume-failed",
          message: `Couldn't resume the ${{ name }} queue.`,
          comment:
            "Error after resuming a queue failed. The placeholder is the queue name.",
        }),
      queuesErrorTitle: t({
        id: "jobs.queues-error-title",
        message: "Couldn't load the queues",
        comment:
          "Title of the message shown when the queue tiles fail to load.",
      }),
      retryAction: t({
        id: "jobs.retry-load-action",
        message: "Try again",
        comment: "Button in an error message that loads the data again. Verb.",
      }),

      // Periodic jobs
      periodicHeading: t({
        id: "jobs.periodic-heading",
        message: "Periodic jobs",
        comment:
          "Heading of the table of jobs that kurra runs on a schedule, such as the advisory sync.",
      }),
      periodicDescription: t({
        id: "jobs.periodic-description",
        message:
          "Jobs kurra runs on a schedule. The next run time is an estimate.",
        comment: "Description under the periodic jobs heading.",
      }),
      periodicLabel: t({
        id: "jobs.periodic-label",
        message: "Periodic jobs",
        comment: "Accessible name of the table of periodic jobs.",
      }),
      periodicColKind: t({
        id: "jobs.periodic-col-kind",
        message: "Job",
        comment: "Table column: the kind of periodic job.",
      }),
      periodicColQueue: t({
        id: "jobs.periodic-col-queue",
        message: "Queue",
        comment: "Table column: the queue a job runs on.",
      }),
      periodicColInterval: t({
        id: "jobs.periodic-col-interval",
        message: "Runs",
        comment: "Table column: how often a periodic job runs.",
      }),
      periodicColLast: t({
        id: "jobs.periodic-col-last",
        message: "Last run",
        comment: "Table column: when and how the job last ran.",
      }),
      periodicColNext: t({
        id: "jobs.periodic-col-next",
        message: "Next run",
        comment: "Table column: when the job is due next.",
      }),
      periodicColActions: t({
        id: "jobs.periodic-col-actions",
        message: "Actions",
        comment: "Table column holding the row's buttons.",
      }),
      neverRun: t({
        id: "jobs.never-run",
        message: "Not run yet",
        comment:
          "Shown in the last run column of a periodic job that has not run.",
      }),
      lastRunLabel: (kind: string) =>
        t({
          id: "jobs.last-run-label",
          message: `Open the last run of ${{ kind }}`,
          comment:
            "Accessible name of the link that opens a periodic job's last run. The placeholder is the job kind.",
        }),
      openRun: t({
        id: "jobs.open-run",
        message: "Details",
        comment:
          "Link beside a periodic job's last run time that opens that run's details.",
      }),
      estimated: t({
        id: "jobs.estimated",
        message: "Estimated",
        comment:
          "Hint shown with a next run time: the time is a prediction, not a promise.",
      }),
      intervalText: (seconds: number) => {
        if (seconds % 86400 === 0)
          return t({
            id: "jobs.interval-days",
            message: plural(seconds / 86400, {
              one: "Every day",
              other: "Every # days",
            }),
            comment: "How often a periodic job runs, in whole days.",
          });
        if (seconds % 3600 === 0)
          return t({
            id: "jobs.interval-hours",
            message: plural(seconds / 3600, {
              one: "Every hour",
              other: "Every # hours",
            }),
            comment: "How often a periodic job runs, in whole hours.",
          });
        if (seconds % 60 === 0)
          return t({
            id: "jobs.interval-minutes",
            message: plural(seconds / 60, {
              one: "Every minute",
              other: "Every # minutes",
            }),
            comment: "How often a periodic job runs, in whole minutes.",
          });
        return t({
          id: "jobs.interval-seconds",
          message: plural(seconds, {
            one: "Every second",
            other: "Every # seconds",
          }),
          comment: "How often a periodic job runs, in seconds.",
        });
      },
      runNowAction: t({
        id: "jobs.run-now-action",
        message: "Run now",
        comment:
          "Button that starts a periodic job straight away instead of waiting for its schedule. Verb.",
      }),
      runNowLabel: (kind: string) =>
        t({
          id: "jobs.run-now-label",
          message: `Run ${{ kind }} now`,
          comment:
            "Accessible name of the Run now button. The placeholder is the job kind.",
        }),
      runNowTitle: (kind: string) =>
        t({
          id: "jobs.run-now-title",
          message: `Run ${{ kind }} now?`,
          comment:
            "Title of the confirmation for starting a periodic job. The placeholder is the job kind.",
        }),
      runNowEffect: t({
        id: "jobs.run-now-effect",
        message:
          "This starts one extra run now. The schedule is not changed, and the job may contact its upstream.",
        comment: "Effect line of the confirmation for running a periodic job.",
      }),
      runNowConfirm: t({
        id: "jobs.run-now-confirm",
        message: "Run now",
        comment: "Button that confirms starting a periodic job. Verb.",
      }),
      ranNow: (kind: string) =>
        t({
          id: "jobs.ran-now",
          message: `Started ${{ kind }}`,
          comment:
            "Notification after a periodic job was started. The placeholder is the job kind.",
        }),
      runNowFailed: (kind: string) =>
        t({
          id: "jobs.run-now-failed",
          message: `Couldn't start ${{ kind }}.`,
          comment:
            "Error after starting a periodic job failed. The placeholder is the job kind.",
        }),
      periodicErrorTitle: t({
        id: "jobs.periodic-error-title",
        message: "Couldn't load the periodic jobs",
        comment:
          "Title of the message shown when the periodic jobs fail to load.",
      }),

      // Jobs table
      resultsHeading: t({
        id: "jobs.results-heading",
        message: "Jobs",
        comment:
          "Heading, visible only to screen readers, above the table of jobs.",
      }),
      tableLabel: t({
        id: "jobs.table-label",
        message: "Background jobs",
        comment: "Accessible name of the table of jobs.",
      }),
      filtersLabel: t({
        id: "jobs.filters-label",
        message: "Job filters",
        comment: "Accessible name of the filter bar above the jobs table.",
      }),
      filterQueue: t({
        id: "jobs.filter-queue",
        message: "Queue",
        comment: "Filter label: the queue a job is on.",
      }),
      filterState: t({
        id: "jobs.filter-state",
        message: "State",
        comment: "Filter label: where a job is in its life.",
      }),
      filterKind: t({
        id: "jobs.filter-kind",
        message: "Kind",
        comment: "Filter label: the kind of work a job does.",
      }),
      anyValue: t({
        id: "jobs.any-value",
        message: "Any",
        comment: "Placeholder of a filter that has no value chosen.",
      }),
      chip: (label: string, value: string) =>
        t({
          id: "jobs.chip",
          message: `${{ label }}: ${{ value }}`,
          comment:
            "An applied filter. The first placeholder is the filter name, the second its value.",
        }),
      colId: t({
        id: "jobs.col-id",
        message: "ID",
        comment: "Table column: the job's identifier.",
      }),
      colKind: t({
        id: "jobs.col-kind",
        message: "Kind",
        comment: "Table column: the kind of work the job does.",
      }),
      colQueue: t({
        id: "jobs.col-queue",
        message: "Queue",
        comment: "Table column: the queue the job is on.",
      }),
      colState: t({
        id: "jobs.col-state",
        message: "State",
        comment: "Table column: where the job is in its life.",
      }),
      colAttempts: t({
        id: "jobs.col-attempts",
        message: "Attempts",
        comment: "Table column: tries made over tries allowed.",
      }),
      colCreated: t({
        id: "jobs.col-created",
        message: "Created",
        comment: "Table column: when the job was created.",
      }),
      colFinished: t({
        id: "jobs.col-finished",
        message: "Finished",
        comment: "Table column: when the job finished.",
      }),
      attempts: (attempt: number, max: number) =>
        t({
          id: "jobs.attempts",
          message: `${{ attempt }}/${{ max }}`,
          comment:
            "Tries made over tries allowed, such as 2/5. Keep the slash.",
        }),
      rowLabel: (kind: string, id: string, state: string) =>
        t({
          id: "jobs.row-label",
          message: `${{ kind }} ${{ id }}, ${{ state }}`,
          comment:
            "Accessible name of a job row: the kind, the id, then the state.",
        }),
      errorTitle: t({
        id: "jobs.error-title",
        message: "Couldn't load jobs",
        comment: "Title of the message shown when the list of jobs fails.",
      }),
      emptyTitle: t({
        id: "jobs.empty-title",
        message: "No jobs yet",
        comment: "Title of the empty state of the jobs table.",
      }),
      emptyDescription: t({
        id: "jobs.empty-description",
        message:
          "Jobs appear here once kurra has background work to do. Finished jobs are removed after a while.",
        comment: "Description of the empty state of the jobs table.",
      }),
      noMatchTitle: t({
        id: "jobs.no-match-title",
        message: "No jobs match your filters",
        comment: "Title shown when filters leave no jobs.",
      }),
      rangeLabel: t({
        id: "jobs.range-label",
        message: "Job pages",
        comment: "Accessible name of the paging controls under the table.",
      }),
      resultAnnouncement: (count: number, more: boolean) =>
        more
          ? t({
              id: "jobs.result-announcement-more",
              message: plural(count, {
                one: "# job, more available",
                other: "# jobs, more available",
              }),
              comment:
                "Announced to screen readers after jobs load, when more can be loaded.",
            })
          : t({
              id: "jobs.result-announcement",
              message: plural(count, { one: "# job", other: "# jobs" }),
              comment: "Announced to screen readers after jobs load.",
            }),
      noPermissionTitle: t({
        id: "jobs.no-permission-title",
        message: "You need access to view background jobs",
        comment: "Title shown when the person may not see background jobs.",
      }),
      noPermissionDescription: t({
        id: "jobs.no-permission-description",
        message:
          "Background jobs are visible to organization owners and auditors. Ask an owner of this organization for access.",
        comment:
          "Description shown when the person may not see background jobs.",
      }),

      // Drawer
      drawerDescription: t({
        id: "jobs.drawer-description",
        message: "What this job is, how it ran and why it failed.",
        comment: "Description under the title of the job drawer.",
      }),
      drawerTitle: (kind: string, id: string) =>
        t({
          id: "jobs.drawer-title",
          message: `${{ kind }} #${{ id }}`,
          comment:
            "Title of the job drawer: the job kind, then its id after a number sign.",
        }),
      scope: (organization: string) =>
        t({
          id: "jobs.scope",
          message: `Organization: ${{ organization }}`,
          comment:
            "Chip naming the organization the jobs belong to. The placeholder is the organization name.",
        }),
      drawerLoading: t({
        id: "jobs.drawer-loading",
        message: "Loading the job",
        comment: "Announced while the job drawer loads.",
      }),
      drawerErrorTitle: t({
        id: "jobs.drawer-error-title",
        message: "Couldn't load this job",
        comment:
          "Title of the message shown when the job drawer fails to load.",
      }),
      drawerGone: t({
        id: "jobs.drawer-gone",
        message:
          "This job no longer exists. Finished jobs are removed after a while.",
        comment: "Shown in the job drawer when the job was not found.",
      }),
      factQueue: t({
        id: "jobs.fact-queue",
        message: "Queue",
        comment: "Label in the job drawer.",
      }),
      factState: t({
        id: "jobs.fact-state",
        message: "State",
        comment: "Label in the job drawer.",
      }),
      factAttempts: t({
        id: "jobs.fact-attempts",
        message: "Attempts",
        comment: "Label in the job drawer: tries made over tries allowed.",
      }),
      factPriority: t({
        id: "jobs.fact-priority",
        message: "Priority",
        comment: "Label in the job drawer.",
      }),
      factTenant: t({
        id: "jobs.fact-tenant",
        message: "Tenant",
        comment: "Label in the job drawer: the tenant the job belongs to.",
      }),
      factTags: t({
        id: "jobs.fact-tags",
        message: "Tags",
        comment: "Label in the job drawer: labels attached to the job.",
      }),
      factCreated: t({
        id: "jobs.fact-created",
        message: "Created",
        comment: "Label in the job drawer.",
      }),
      factScheduled: t({
        id: "jobs.fact-scheduled",
        message: "Scheduled for",
        comment: "Label in the job drawer: when the job was due to run.",
      }),
      factAttempted: t({
        id: "jobs.fact-attempted",
        message: "Last attempt",
        comment: "Label in the job drawer: when the job last ran.",
      }),
      factFinalized: t({
        id: "jobs.fact-finalized",
        message: "Finished",
        comment: "Label in the job drawer: when the job finished.",
      }),
      factAttemptedBy: t({
        id: "jobs.fact-attempted-by",
        message: "Run by",
        comment: "Label in the job drawer: the workers that ran the job.",
      }),
      copyId: t({
        id: "jobs.copy-id",
        message: "Copy job ID",
        comment:
          "Accessible name of a button that copies the job's identifier. Verb.",
      }),
      argsHeading: t({
        id: "jobs.args-heading",
        message: "Arguments",
        comment: "Heading in the job drawer: the input the job was given.",
      }),
      argsLabel: t({
        id: "jobs.args-label",
        message: "Job arguments",
        comment:
          "Accessible name of the code block that shows the job's input.",
      }),
      errorsHeading: t({
        id: "jobs.errors-heading",
        message: "Errors",
        comment:
          "Heading in the job drawer: the failed attempts, newest first.",
      }),
      errorsLabel: t({
        id: "jobs.errors-label",
        message: "Job errors, newest first",
        comment: "Accessible name of the list of failed attempts.",
      }),
      noErrors: t({
        id: "jobs.no-errors",
        message: "No attempt has failed.",
        comment: "Shown in the job drawer when the job has no recorded errors.",
      }),
      errorAttempt: (attempt: number) =>
        t({
          id: "jobs.error-attempt",
          message: `Attempt ${{ attempt }}`,
          comment:
            "Start of a line in the job drawer's error list, followed by the word for failed. The placeholder is the attempt number.",
        }),
      errorVerb: t({
        id: "jobs.error-verb",
        message: "failed",
        comment:
          "Past tense verb after an attempt number in the job drawer's error list, as in Attempt 2 failed.",
      }),
      errorTime: t({
        id: "jobs.error-time",
        message: "Failed at",
        comment: "Label in an expanded failed attempt: when it failed.",
      }),
      errorMessage: t({
        id: "jobs.error-message",
        message: "Error",
        comment: "Label in an expanded failed attempt: the error text.",
      }),
      traceLabel: (attempt: number) =>
        t({
          id: "jobs.trace-label",
          message: `Stack trace of attempt ${{ attempt }}`,
          comment:
            "Accessible name of the code block holding a failed attempt's stack trace.",
        }),
      showTrace: t({
        id: "jobs.show-trace",
        message: "Show stack trace",
        comment: "Button that reveals a stack trace. Verb.",
      }),
      hideTrace: t({
        id: "jobs.hide-trace",
        message: "Hide stack trace",
        comment: "Button that hides a stack trace. Verb.",
      }),
      none: t({
        id: "jobs.none",
        message: "None",
        comment: "Shown when a job has no tags.",
      }),

      // Retry and cancel
      retryJobAction: t({
        id: "jobs.retry-job-action",
        message: "Retry job",
        comment: "Button that runs a failed or finished job again. Verb.",
      }),
      cancelJobAction: t({
        id: "jobs.cancel-job-action",
        message: "Cancel job",
        comment: "Button that stops a job that has not finished. Verb.",
      }),
      retryBlockedInFlight: t({
        id: "jobs.retry-blocked-in-flight",
        message: "A job that is running or ready to run can't be retried.",
        comment: "Reason the Retry job button is unavailable.",
      }),
      cancelBlockedFinished: t({
        id: "jobs.cancel-blocked-finished",
        message: "A finished job can't be cancelled.",
        comment: "Reason the Cancel job button is unavailable.",
      }),
      retryTitle: (kind: string, id: string) =>
        t({
          id: "jobs.retry-title",
          message: `Retry ${{ kind }} #${{ id }}?`,
          comment:
            "Title of the confirmation for retrying a job. The placeholders are the job kind and id.",
        }),
      retryEffect: t({
        id: "jobs.retry-effect",
        message:
          "The job goes back to the queue and runs again as soon as a worker is free.",
        comment: "Effect line of the confirmation for retrying a job.",
      }),
      retryConfirm: t({
        id: "jobs.retry-confirm",
        message: "Retry job",
        comment: "Button that confirms retrying a job. Verb.",
      }),
      retried: (kind: string, id: string) =>
        t({
          id: "jobs.retried",
          message: `Retrying ${{ kind }} #${{ id }}`,
          comment:
            "Notification after a job was queued to run again. The placeholders are the job kind and id.",
        }),
      retryFailed: t({
        id: "jobs.retry-failed",
        message: "Couldn't retry the job.",
        comment: "Error after retrying a job failed.",
      }),
      cancelTitle: (kind: string, id: string) =>
        t({
          id: "jobs.cancel-title",
          message: `Cancel ${{ kind }} #${{ id }}?`,
          comment:
            "Title of the confirmation for cancelling a job. The placeholders are the job kind and id.",
        }),
      cancelEffect: t({
        id: "jobs.cancel-effect",
        message:
          "The job stops and will not run again unless you retry it. A job that is already running may finish its current attempt.",
        comment: "Effect line of the confirmation for cancelling a job.",
      }),
      cancelConfirm: t({
        id: "jobs.cancel-confirm",
        message: "Cancel job",
        comment: "Button that confirms cancelling a job. Verb.",
      }),
      cancelled: (kind: string, id: string) =>
        t({
          id: "jobs.cancelled",
          message: `Cancelled ${{ kind }} #${{ id }}`,
          comment:
            "Notification after a job was cancelled. The placeholders are the job kind and id.",
        }),
      cancelFailed: t({
        id: "jobs.cancel-failed",
        message: "Couldn't cancel the job.",
        comment: "Error after cancelling a job failed.",
      }),
      conflictRetry: t({
        id: "jobs.conflict-retry",
        message:
          "The job is running or ready to run, so it can't be retried now. Refresh to see its current state.",
        comment:
          "Shown when the server refuses a retry because of the job's state.",
      }),
      conflictCancel: t({
        id: "jobs.conflict-cancel",
        message:
          "The job has already finished, so it can't be cancelled. Refresh to see its current state.",
        comment:
          "Shown when the server refuses a cancel because of the job's state.",
      }),
      conflictPause: t({
        id: "jobs.conflict-pause",
        message: "The queue's state changed. Refresh to see it.",
        comment: "Shown when the server refuses a pause or resume.",
      }),
      recordedInAudit: t({
        id: "jobs.recorded-in-audit",
        message: "This is recorded in the activity log.",
        comment: "Consequence listed in the confirmations on the jobs page.",
      }),
    }),
    [t],
  );
}

export type JobsMessages = ReturnType<typeof useJobsMessages>;
