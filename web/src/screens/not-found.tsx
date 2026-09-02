import { Link } from "@tanstack/react-router";

import { Button } from "@/components/ui/button";

// Rendered by the root route's notFoundComponent (routes/__root.tsx) for
// any URL that doesn't match a route in the tree — e.g. /dashboard/blah. The
// Go backend's SPA fallback (internal/api/spa.go) and vite's own dev-
// server fallback both already serve index.html for a path like this,
// so this is what actually decides what the visitor sees; a raw HTTP
// 404 never reaches the browser for anything under /dashboard/*.
//
// Standalone, not wrapped in AppShell: routing failed before the
// _authenticated layout's own beforeLoad ever ran, so there's no
// guarantee a session (or its identity) is available here. "Back to
// kurra" links to "/" — the same smart entry point sign-in itself is,
// routing an already-authenticated visitor straight to the dashboard
// rather than back through sign-in.
export function NotFound() {
  return (
    <main className="flex min-h-screen items-center justify-center bg-bg px-4">
      <div className="w-full max-w-sm rounded-[var(--radius)] border border-border bg-surface p-8 text-center shadow-sm">
        <div className="mb-6 flex items-center justify-center gap-2 font-mono text-lg font-semibold tracking-tight text-text">
          <span className="flex h-[26px] w-[26px] items-center justify-center rounded-[7px] bg-primary text-primary-foreground">
            <svg
              width="14"
              height="14"
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              strokeWidth="2.2"
              strokeLinecap="round"
              strokeLinejoin="round"
              aria-hidden="true"
            >
              <path d="m21 16-9 5-9-5" />
              <path d="m3 7 9 5 9-5" />
              <path d="M12 22V12" />
              <path d="m21 7-9-5-9 5" />
            </svg>
          </span>
          KURRA
        </div>
        <div className="mb-1 font-mono text-4xl font-bold text-text">404</div>
        <h1 className="mb-2 text-base font-semibold text-text">
          Page not found
        </h1>
        <p className="mb-6 text-sm text-text-muted">
          There&apos;s nothing at this address — it may have moved, or never
          existed.
        </p>
        <Button asChild className="w-full">
          <Link to="/">Back to Kurra</Link>
        </Button>
      </div>
    </main>
  );
}
