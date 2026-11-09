import type { ReactNode } from "react";

import { AnchorTarget } from "@/components/anchor-nav";

/**
 * One section of the page: the heading (the anchor target the section list links to: link text equals heading,
 * ANC-01), its description, then the content. The heading is an h2 under the page's h1.
 */
export function Section({
  id,
  title,
  description,
  children,
}: {
  id: string;
  title: string;
  description?: ReactNode;
  children: ReactNode;
}) {
  return (
    <section
      aria-labelledby={id}
      data-slot="org-settings-section"
      data-section={id}
      className="min-w-0"
    >
      <div className="grid min-w-0 gap-1 pt-6 pb-3">
        <AnchorTarget
          id={id}
          className="m-0 min-w-0 text-section text-fg-default"
        >
          {title}
        </AnchorTarget>
        {description ? (
          <p
            data-slot="org-settings-section-description"
            className="m-0 text-small text-fg-muted"
          >
            {description}
          </p>
        ) : null}
      </div>
      <div className="grid min-w-0 gap-4 [&_[data-slot=empty-state-description]]:max-w-[min(600px,100%)] [&_[data-slot=empty-state-description]]:leading-[1.7]">
        {children}
      </div>
    </section>
  );
}
