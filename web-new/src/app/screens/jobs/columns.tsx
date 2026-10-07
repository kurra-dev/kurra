import { useMemo } from "react";

import { Link } from "@/components/link";
import type { TableColumn } from "@/components/table";
import { EMPTY_VALUE } from "@/hooks";

import { Timestamp } from "../../lib/timestamp";
import type { Job } from "../../lib/types-jobs";
import { JobStatePill } from "./job-state-pill";
import { useJobsMessages } from "./jobs.messages";

/** Columns in the order a person scans a job: which, where, how it stands, how many tries, when. */
export function useJobColumns(
  zone: string,
  onOpen: (job: Job) => void,
): readonly TableColumn<Job>[] {
  const t = useJobsMessages();
  return useMemo<readonly TableColumn<Job>[]>(
    () => [
      {
        id: "id",
        header: t.colId,
        priority: 1,
        mono: true,
        width: 110,
        cell: (j) => (
          <Link
            href={`?job=${encodeURIComponent(j.id)}`}
            mono
            onClick={(event) => {
              // A plain click opens the drawer in place; a modified one (new tab) follows the href.
              if (
                event.button !== 0 ||
                event.metaKey ||
                event.ctrlKey ||
                event.shiftKey ||
                event.altKey
              )
                return;
              event.preventDefault();
              onOpen(j);
            }}
          >
            {j.id}
          </Link>
        ),
      },
      {
        id: "kind",
        header: t.colKind,
        priority: 1,
        identity: true,
        mono: true,
        minWidth: 200,
        cell: (j) => j.kind,
      },
      {
        id: "queue",
        header: t.colQueue,
        priority: 2,
        mono: true,
        minWidth: 100,
        cell: (j) => j.queue,
      },
      {
        id: "state",
        header: t.colState,
        priority: 1,
        width: 130,
        cell: (j) => <JobStatePill state={j.state} />,
      },
      {
        id: "attempts",
        header: t.colAttempts,
        kind: "numeric",
        priority: 2,
        width: 100,
        cell: (j) => t.attempts(j.attempt, j.max_attempts),
      },
      {
        id: "created",
        header: t.colCreated,
        priority: 2,
        width: 220,
        cell: (j) => <Timestamp iso={j.created_at} timeZone={zone} />,
      },
      {
        id: "finished",
        header: t.colFinished,
        priority: 3,
        width: 220,
        cell: (j) =>
          j.finalized_at ? (
            <Timestamp iso={j.finalized_at} timeZone={zone} />
          ) : (
            EMPTY_VALUE
          ),
      },
    ],
    [t, zone, onOpen],
  );
}
