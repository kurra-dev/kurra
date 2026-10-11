import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

import { useFormat } from "@/lib/i18n";

export type TimelineMessages = {
  today: string;
  yesterday: string;
  workloadIdentityLabel: string;
  detailsLabel: string;
  loadMoreLabel: string;
  emptyLabel: string;
  retryLabel: string;
  loadingLabel: string;
  justNow: string;
  ago: (n: number, unit: "m" | "h" | "d") => string;
  eventLabel: (e: {
    actor: string;
    verb: string;
    object: string;
    verdict?: string;
  }) => string;
};

const AGO_UNIT = { m: "minute", h: "hour", d: "day" } as const;

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useTimelineMessages(): TimelineMessages {
  const { t } = useLingui();
  const format = useFormat();
  return useMemo(() => {
    const verdictWord = (verdict: string): string => {
      switch (verdict) {
        case "allowed":
          return t({
            id: "timeline.verdict-allowed",
            message: "Allowed",
            comment:
              "A decision on a package version, read after the event description by screen readers.",
          });
        case "quarantined":
          return t({
            id: "timeline.verdict-quarantined",
            message: "Quarantined",
            comment:
              "A decision on a package version, read after the event description by screen readers.",
          });
        case "blocked":
          return t({
            id: "timeline.verdict-blocked",
            message: "Blocked",
            comment:
              "A decision on a package version, read after the event description by screen readers.",
          });
        default:
          return verdict;
      }
    };
    return {
      today: t({
        id: "timeline.today",
        message: "Today",
        comment: "Heading above the events that happened today.",
      }),
      yesterday: t({
        id: "timeline.yesterday",
        message: "Yesterday",
        comment: "Heading above the events that happened yesterday.",
      }),
      workloadIdentityLabel: t({
        id: "timeline.workload-identity",
        message: "Workload identity",
        comment:
          "Names the kind of actor when a CI job's own identity did something. A name follows it, for example Workload identity ci-deploy.",
      }),
      detailsLabel: t({
        id: "timeline.details",
        message: "Details",
        comment: "Button that shows or hides the extra details of an event.",
      }),
      loadMoreLabel: t({
        id: "timeline.load-more",
        message: "Load more",
        comment: "Button that loads the next older events.",
      }),
      emptyLabel: t({
        id: "timeline.empty",
        message: "No activity yet",
        comment: "Shown when there are no events to list.",
      }),
      retryLabel: t({
        id: "timeline.retry",
        message: "Try again",
        comment: "Button that repeats a failed load of the events.",
      }),
      loadingLabel: t({
        id: "timeline.loading",
        message: "Loading events",
        comment: "Screen reader text while the list of events loads.",
      }),
      justNow: t({
        id: "timeline.just-now",
        message: "Just now",
        comment: "Age of an event that happened less than a minute ago.",
      }),
      ago: (n, unit) => format.relativeTime(-n, AGO_UNIT[unit]),
      eventLabel: ({ actor, verb, object, verdict }) =>
        verdict
          ? t({
              id: "timeline.event-label-verdict",
              message: `${{ actor }} ${{ verb }} ${{ object }}, ${{ verdict: verdictWord(verdict) }}`,
              comment:
                "Accessible name of an event's details. Actor is a person or system, verb is past tense, object is a package or credential, and the last part is the decision.",
            })
          : t({
              id: "timeline.event-label",
              // eslint-disable-next-line lingui/no-single-variables-to-translate -- the sentence is its three parts, so translators can reorder them
              message: `${{ actor }} ${{ verb }} ${{ object }}`,
              comment:
                "Accessible name of an event's details. Actor is a person or system, verb is past tense, and object is a package or credential.",
            }),
    };
  }, [t, format]);
}
