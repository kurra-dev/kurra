import { Link } from "@tanstack/react-router";

// Placeholder dashboard shell (sidebar + topbar) — mirrors Dashboard.dc.html's
// layout/alignment, not its content. Real data wiring is Phase 1, blocked on
// session auth landing (the frontend plan §8).
const NAV_ITEMS = [
  "Dashboard",
  "Upstreams",
  "Credentials",
  "Tokens",
  "Users",
  "Usage",
];

export function Dashboard() {
  return (
    <div className="flex min-h-screen bg-bg text-text">
      <aside className="flex w-[235px] shrink-0 flex-col border-r border-border-strong bg-surface">
        <div className="flex h-9 items-center px-4 font-mono text-sm font-semibold">
          kurra
        </div>
        <nav className="mt-4 flex flex-col gap-1 px-2">
          {NAV_ITEMS.map((item) => (
            <span
              key={item}
              className="rounded-[var(--radius)] px-3 py-2 text-sm text-text-muted hover:bg-surface-alt hover:text-text"
            >
              {item}
            </span>
          ))}
        </nav>
      </aside>
      <div className="flex flex-1 flex-col">
        <header className="flex h-9 items-center justify-end border-b border-border-strong bg-surface px-4 text-sm text-text-muted">
          <Link to="/" className="hover:text-text">
            Sign out
          </Link>
        </header>
        <main className="flex-1 p-6">
          <p className="text-sm text-text-muted">
            Placeholder — real screens land once session auth and the
            list-route backend gaps are closed (see the frontend plan §8).
          </p>
        </main>
      </div>
    </div>
  );
}
