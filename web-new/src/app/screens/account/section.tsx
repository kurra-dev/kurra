import type { ReactNode } from "react";

import { AnchorTarget } from "@/components/anchor-nav";
import {
  SectionHeader,
  SectionHeaderActions,
  SectionHeaderDescription,
  SectionHeaderTitle,
  type SectionHeaderAction,
} from "@/components/section-header";

/**
 * One section of the page: a plain section header whose title is the anchor target the rail links to (the
 * link text equals the heading, ANC-01), then the section's content. Actions are ghost buttons, at most two (SCH-02, SCH-03).
 */
export function Section({
  id,
  title,
  description,
  actions,
  children,
}: {
  id: string;
  title: string;
  description?: ReactNode;
  actions?: readonly [] | readonly [SectionHeaderAction];
  children: ReactNode;
}) {
  return (
    <section
      aria-labelledby={id}
      data-slot="account-section"
      className="min-w-0"
    >
      <SectionHeader>
        <SectionHeaderTitle asChild>
          <AnchorTarget id={id}>{title}</AnchorTarget>
        </SectionHeaderTitle>
        {description ? (
          <SectionHeaderDescription>{description}</SectionHeaderDescription>
        ) : null}
        {actions && actions.length > 0 ? (
          <SectionHeaderActions actions={actions} />
        ) : null}
      </SectionHeader>
      <div className="grid min-w-0 gap-4">{children}</div>
    </section>
  );
}
