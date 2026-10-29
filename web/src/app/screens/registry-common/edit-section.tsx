import type { ReactNode, Ref } from "react";

import { useRegistryCommonMessages } from "./registry-common.messages";

/** Under the form's Save bar: says the sections below are not saved with it, because they take effect at once. */
export function EditSectionsNote() {
  const t = useRegistryCommonMessages();
  return (
    <p className="m-0 max-w-form text-small text-fg-muted">
      {t.editSectionsNote}
    </p>
  );
}

/**
 * One section of a registry's Edit page, below its form: a divider, the heading and what it is for, the button that adds
 * to it at the right of the heading, then the content. Every section has the form's own width, so the page is one column.
 * The heading is an h2 under the page's h1.
 */
export function EditSection({
  id,
  title,
  description,
  action,
  children,
  ref,
}: {
  id: string;
  title: string;
  description: ReactNode;
  /** The button that adds to the section, opening a dialog. */
  action?: ReactNode;
  children: ReactNode;
  ref?: Ref<HTMLElement>;
}) {
  return (
    <section
      ref={ref}
      aria-labelledby={id}
      data-slot="edit-section"
      className="grid min-w-0 max-w-form scroll-mt-4 gap-3 border-t border-border-default pt-6"
    >
      <div className="flex min-w-0 items-start justify-between gap-3">
        <div className="grid min-w-0 gap-1">
          <h2 id={id} className="m-0 text-section text-fg-default">
            {title}
          </h2>
          <p className="m-0 text-small text-fg-muted">{description}</p>
        </div>
        {action ? <div className="shrink-0">{action}</div> : null}
      </div>
      {children}
    </section>
  );
}
