import { Link } from "@tanstack/react-router";

import { useNotFoundMessages } from "../app-shell-chrome.messages";

// The root route's notFoundComponent: any URL under /dashboard-new/ that matches no route. Standalone
// (no shell): routing failed before any layout, so no session is guaranteed.
export function NotFound() {
  const m = useNotFoundMessages();
  return (
    <main
      data-slot="not-found"
      className="flex min-h-screen items-center justify-center bg-bg-canvas p-6"
    >
      <div className="flex max-w-form flex-col gap-3 rounded-panel border border-border-default bg-bg-surface p-6 text-center">
        <p className="text-mono text-fg-muted">404</p>
        <h1 className="text-page text-fg-default">{m.title}</h1>
        <p className="text-body text-fg-muted">{m.body}</p>
        <Link to="/" className="text-body-strong text-brand">
          {m.link}
        </Link>
      </div>
    </main>
  );
}
