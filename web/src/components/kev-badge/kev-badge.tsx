import type { ComponentProps } from "react";

import { Icon } from "@/components/icon";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/tooltip";
import type { KevEntry } from "@/lib/kev";
import { useKevMessages } from "@/lib/kev.messages";
import { cn } from "@/lib/utils";

import { kevBadgeVariants } from "./kev-badge.variants";

export type KevBadgeProps = Omit<
  ComponentProps<"span">,
  "role" | "tabIndex" | "onClick" | "children" | "color"
> & {
  /**
   * The catalogue entries of the advisory's CVEs, most significant first. Nothing renders for none: absence is the
   * normal case and a negative badge would read as an assurance the catalogue cannot give.
   */
  entries: readonly Pick<KevEntry, "cve">[] | null | undefined;
  /** Off where the surrounding surface already explains the entry. */
  tip?: boolean;
};

/**
 * CISA lists this advisory's CVE as exploited in the wild. The first entry's CVE is named for assistive technology
 * and in the tooltip, and "+N" counts the rest when the advisory has several. A list row passes its one most
 * significant entry.
 */
export function KevBadge({
  entries,
  tip = true,
  className,
  ...rest
}: KevBadgeProps) {
  const m = useKevMessages();
  if (!entries?.length) return null;
  const first = entries[0]!;
  const more = entries.length - 1;
  const badge = (
    <span
      {...rest}
      data-slot="kev-badge"
      tabIndex={tip ? 0 : undefined}
      className={cn(kevBadgeVariants(), tip && "focus-ring", className)}
    >
      <span className="sr-only">{m.srName(first.cve, more)}: </span>
      <Icon name="exploited" size={12} />
      <span>{m.badgeLabel}</span>
      {more > 0 ? (
        <span className="tabular-nums" aria-hidden="true">
          {m.more(more)}
        </span>
      ) : null}
    </span>
  );
  if (!tip) return badge;
  return (
    <Tooltip>
      <TooltipTrigger>{badge}</TooltipTrigger>
      <TooltipContent>{m.tooltip(first.cve)}</TooltipContent>
    </Tooltip>
  );
}
