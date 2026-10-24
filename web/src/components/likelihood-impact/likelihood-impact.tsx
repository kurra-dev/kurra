import type { ComponentProps } from "react";

import { ExploitLikelihood } from "@/components/exploit-likelihood";
import { SeverityPill } from "@/components/severity-pill";
import { patchPriority, type EpssReading } from "@/lib/epss";
import { useEpssMessages } from "@/lib/epss.messages";
import { useKevMessages } from "@/lib/kev.messages";
import { cn } from "@/lib/utils";

export type LikelihoodImpactProps = Omit<
  ComponentProps<"div">,
  "children" | "color"
> & {
  /** The advisory's severity word, from any source. */
  severity: string | null | undefined;
  reading: EpssReading | null | undefined;
  /** CISA lists the advisory's CVE as exploited in the wild: "patch first", and why. */
  kev?: boolean;
};

/**
 * How bad (severity) beside how likely (exploit likelihood), with the one-line reading of the two together. When
 * the advisory is on CISA's known-exploited list the reading is "patch first" and says that is the reason.
 */
export function LikelihoodImpact({
  severity,
  reading,
  kev = false,
  className,
  ...rest
}: LikelihoodImpactProps) {
  const m = useEpssMessages();
  const km = useKevMessages();
  const priority = patchPriority(severity, reading?.tier, kev);
  return (
    <div
      {...rest}
      data-slot="likelihood-impact"
      className={cn("flex min-w-0 flex-col gap-2", className)}
    >
      <div className="flex flex-wrap items-start gap-x-6 gap-y-2">
        <div className="flex flex-col gap-1">
          <span className="text-small text-fg-muted">{m.howBad}</span>
          <SeverityPill severity={severity} />
        </div>
        <div className="flex flex-col gap-1">
          <span className="text-small text-fg-muted">{m.howLikely}</span>
          <ExploitLikelihood reading={reading} />
        </div>
      </div>
      {priority ? (
        <p
          data-slot="likelihood-impact-priority"
          className="m-0 text-body-medium"
        >
          {m.priority(priority)}
        </p>
      ) : null}
      {kev ? (
        <p
          data-slot="likelihood-impact-reason"
          className="m-0 text-small text-fg-muted"
        >
          {km.priorityReason}
        </p>
      ) : null}
    </div>
  );
}
