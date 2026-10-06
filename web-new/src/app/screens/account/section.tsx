import type { ReactNode } from "react";

import { AnchorTarget } from "@/components/anchor-nav";
import { Button } from "@/components/button";

export type SectionAction = {
  id: string;
  label: string;
  leading?: ReactNode;
  onSelect: () => void;
  /** Drawn, but not available, with this reason. */
  unavailableReason?: string;
};

/**
 * One section of the page: the heading (the anchor target the rail links to, link text equals heading, ANC-01),
 * then its description, then the section's content. The description comes before the action in the DOM and in the
 * reading order; the action floats to the right of the text block on the same row and wraps below it when the row
 * is narrow, so it stays reachable. One ghost action at most (SCH-02, SCH-03). The shared `section-header` puts its
 * actions before the description in the DOM, so this page lays the header out itself.
 */
export function Section({
  id,
  title,
  description,
  action,
  children,
}: {
  id: string;
  title: string;
  description?: ReactNode;
  action?: SectionAction;
  children: ReactNode;
}) {
  return (
    <section
      aria-labelledby={id}
      data-slot="account-section"
      className="min-w-0"
    >
      <div
        data-slot="account-section-header"
        className="flex w-full flex-wrap items-start justify-between gap-x-4 gap-y-2 pt-6 pb-3"
      >
        <div className="grid min-w-0 flex-[1_1_20rem] gap-1">
          <AnchorTarget
            id={id}
            className="m-0 min-w-0 text-section text-fg-default"
          >
            {title}
          </AnchorTarget>
          {description ? (
            <p
              data-slot="account-section-description"
              className="m-0 max-w-[68ch] text-small text-fg-muted"
            >
              {description}
            </p>
          ) : null}
        </div>
        {action ? (
          <Button
            variant="ghost"
            leading={action.leading}
            data-action={action.id}
            onClick={action.onSelect}
            {...(action.unavailableReason
              ? { unavailable: { reason: action.unavailableReason } }
              : {})}
          >
            {action.label}
          </Button>
        ) : null}
      </div>
      <div className="grid min-w-0 gap-4">{children}</div>
    </section>
  );
}
