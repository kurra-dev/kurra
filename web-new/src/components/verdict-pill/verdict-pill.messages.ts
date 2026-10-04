import { useMemo } from "react";
import { i18n } from "@lingui/core";
import { msg } from "@lingui/core/macro";
import { useLingui } from "@lingui/react/macro";

/** The three decisions kurra can reach about a package version. */
export type Decision = "allowed" | "quarantined" | "blocked";

/**
 * A decision, or `"scanning"`, which is kept only so older callers still compile. No such decision exists: a pill
 * given it draws the no-decision dash, never a label of its own.
 */
export type Verdict = Decision | "scanning";

export type VerdictPillMessages = {
  labels: Record<Decision, string>;
  reasonSeparator: string;
  emptyLabel: string;
  loadingLabel: string;
};

const labels = {
  allowed: msg({
    id: "verdict-pill.allowed",
    message: "Allowed",
    comment:
      "A decision about a package version: nothing stopped it. It does not mean the package is safe.",
  }),
  quarantined: msg({
    id: "verdict-pill.quarantined",
    message: "Quarantined",
    comment: "A decision about a package version: kurra holds it back.",
  }),
  blocked: msg({
    id: "verdict-pill.blocked",
    message: "Blocked",
    comment: "A decision about a package version: kurra refuses to serve it.",
  }),
};

const empty = msg({
  id: "verdict-pill.empty-label",
  message: "No decision",
  comment:
    "Read by screen readers where a package version has no decision to show. Sighted readers see a dash.",
});

/** The label of a decision, for text outside React. A missing decision reads as no decision. */
export function verdictLabel(verdict: Verdict): string {
  return i18n._(verdict === "scanning" ? empty : labels[verdict]);
}

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useVerdictMessages(): VerdictPillMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      labels: {
        allowed: t(labels.allowed),
        quarantined: t(labels.quarantined),
        blocked: t(labels.blocked),
      },
      reasonSeparator: t({
        id: "verdict-pill.reason-separator",
        message: ": ",
        comment:
          "Read by screen readers between the decision and the reason that follows it, for example Blocked: advisory GHSA-xxxx-xxxx-xxxx.",
      }),
      emptyLabel: t(empty),
      loadingLabel: t({
        id: "verdict-pill.loading-label",
        message: "Loading decision",
        comment: "Read by screen readers while a decision is loading.",
      }),
    }),
    [t],
  );
}
