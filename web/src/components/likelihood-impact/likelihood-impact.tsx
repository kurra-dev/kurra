import type { ComponentProps } from "react";

import { ExploitLikelihood } from "@/components/exploit-likelihood";
import { SeverityPill } from "@/components/severity-pill";
import { patchPriority, type EpssReading } from "@/lib/epss";
import { useEpssMessages } from "@/lib/epss.messages";
import { cn } from "@/lib/utils";

export type LikelihoodImpactProps = Omit<
  ComponentProps<"div">,
  "children" | "color"
> & {
  /** The advisory's severity word, from any source. */
  severity: string | null | undefined;
  reading: EpssReading | null | undefined;
};

/** How bad (severity) beside how likely (exploit likelihood), with the one-line reading of the two together. */
export function LikelihoodImpact({
  severity,
  reading,
  className,
  ...rest
}: LikelihoodImpactProps) {
  const m = useEpssMessages();
  const priority = patchPriority(severity, reading?.tier);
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
    </div>
  );
}
