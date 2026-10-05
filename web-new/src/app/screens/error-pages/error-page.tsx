import { useEffect, useLayoutEffect, useRef, type ReactNode } from "react";

import { useErrorChrome, type ErrorChrome } from "./chrome";
import { useErrorPagesMessages } from "./error-pages.messages";
import type { ErrorStatus } from "./status";

export interface ErrorPageProps {
  status: ErrorStatus;
  /** Browser tab title. */
  documentTitle: string;
  /** The one h1. It takes focus on mount. */
  title: string;
  description: ReactNode;
  /** Extra content between the description and the actions (a note, the reference). */
  children?: ReactNode;
  /** The buttons: primary first. */
  actions: ReactNode;
  /** Defaults to the surrounding chrome: in the frame when there is one, else the bare canvas. */
  chrome?: ErrorChrome;
}

function useDocumentTitle(title: string) {
  // Before the page's own content paints.
  useLayoutEffect(() => {
    const previous = document.title;
    document.title = title;
    return () => {
      document.title = previous;
    };
  }, [title]);
}

// The mark only: the same brand square as the app frame's logo, without a link (this canvas has no navigation).
function BareHeader() {
  const m = useErrorPagesMessages();
  return (
    <header className="flex items-center gap-2 p-6">
      <span
        aria-hidden="true"
        className="grid size-7 flex-none place-items-center rounded-control bg-brand text-on-brand [font:600_14px/1_var(--font-mono)]"
      >
        k
      </span>
      <span className="text-body-strong text-fg-default">{m.productName}</span>
    </header>
  );
}

/**
 * The shared status page. A caption with the status code, one h1 that takes focus, one plain sentence, and actions.
 * Two chromes: `bare` (logo only, own landmark) for pages with no session context, and `shell` (content only, the
 * frame's main landmark is already there).
 */
export function ErrorPage({
  status,
  documentTitle,
  title,
  description,
  children,
  actions,
  chrome,
}: ErrorPageProps) {
  const m = useErrorPagesMessages();
  const inherited = useErrorChrome();
  const mode = chrome ?? inherited;
  const headingRef = useRef<HTMLHeadingElement>(null);
  useDocumentTitle(documentTitle);
  useEffect(() => {
    headingRef.current?.focus();
  }, []);

  const content = (
    <div
      data-slot="error-page"
      data-status={status}
      data-chrome={mode}
      className="flex w-full max-w-form flex-col gap-3"
    >
      <p className="m-0 text-mono text-fg-muted">{m.statusCaption(status)}</p>
      <h1
        ref={headingRef}
        tabIndex={-1}
        className="m-0 text-page text-fg-default outline-none"
      >
        {title}
      </h1>
      <p className="m-0 text-body text-fg-muted">{description}</p>
      {children}
      <div className="mt-2 flex flex-wrap gap-3">{actions}</div>
    </div>
  );

  if (mode === "shell") {
    return <div className="px-4 py-10 sm:px-6 sm:py-14">{content}</div>;
  }
  return (
    <div className="flex min-h-screen flex-col bg-bg-canvas">
      <BareHeader />
      <main className="flex flex-1 items-start justify-center px-4 pb-16 pt-10 sm:px-6 sm:pt-20">
        {content}
      </main>
    </div>
  );
}
