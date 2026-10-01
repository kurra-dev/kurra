import type { ComponentProps } from "react";

import { cn } from "@/lib/utils";

import { severityLevel } from "./severity-pill.level";
import {
  defaultSeverityMessages,
  type SeverityPillMessages,
} from "./severity-pill.messages";
import { severityPillVariants } from "./severity-pill.variants";

export type SeverityPillProps = Omit<
  ComponentProps<"span">,
  "role" | "tabIndex" | "onClick" | "children" | "color"
> & {
  /** Any source's severity word: low, moderate or medium, high, critical, info or none, any case. Unknown is drawn neutral. */
  severity: string | null | undefined;
  /** The word to show when the source's own differs (CVSS says Medium where npm says moderate). The colour follows `severity`. */
  label?: string;
  messages?: Partial<Omit<SeverityPillMessages, "labels">> & {
    labels?: Partial<SeverityPillMessages["labels"]>;
  };
};

/**
 * The severity of an advisory or a vulnerability, with its own colour scale (`--severity-*`) that never reuses the
 * verdict hues. Always the word, with a coloured border and tint; a shape (rounded rectangle, not the
 * verdict pill's round) keeps it apart from Allowed, Quarantined and Blocked. One component for every page.
 */
export function SeverityPill({
  severity,
  label,
  messages,
  className,
  ...rest
}: SeverityPillProps) {
  const level = severityLevel(severity);
  const labels = { ...defaultSeverityMessages.labels, ...messages?.labels };
  // An unknown severity keeps the source's own word when there is one.
  const text =
    label ?? (level === "unknown" && severity ? severity : labels[level]);
  return (
    <span
      {...rest}
      data-slot="severity-pill"
      data-severity={level}
      className={cn(severityPillVariants({ level }), className)}
    >
      {text}
    </span>
  );
}
