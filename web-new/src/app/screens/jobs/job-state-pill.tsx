import type { ComponentProps } from "react";

import { cn } from "@/lib/utils";

import { jobStateTone, type JobStateTone } from "./job-actions";
import { jobStateLabel } from "./jobs.messages";

// The same tint tokens as the verdict and severity pills. The word is always shown, so colour is never the only cue.
const TONE_CLASS: Record<JobStateTone, string> = {
  info: "border border-solid border-severity-info-bd bg-severity-info-bg text-severity-info",
  neutral: "pill-border bg-bg-subtle text-fg-muted",
  muted:
    "border border-dashed border-border-default bg-bg-subtle text-fg-subtle",
  warning: "pill-border bg-verdict-quarantine-bg text-verdict-quarantine",
  success: "pill-border bg-verdict-allow-bg text-verdict-allow",
  danger: "pill-border bg-verdict-block-bg text-verdict-block",
};

export type JobStatePillProps = Omit<
  ComponentProps<"span">,
  "children" | "color"
> & { state: string };

/** A job's state as a coloured word. */
export function JobStatePill({ state, className, ...rest }: JobStatePillProps) {
  const tone = jobStateTone(state);
  return (
    <span
      {...rest}
      data-slot="job-state-pill"
      data-state={state}
      data-tone={tone}
      className={cn(
        "inline-flex h-5 shrink-0 items-center whitespace-nowrap rounded-pill pad-chip text-small-strong forced-colors:bg-transparent",
        TONE_CLASS[tone],
        className,
      )}
    >
      {jobStateLabel(state)}
    </span>
  );
}
