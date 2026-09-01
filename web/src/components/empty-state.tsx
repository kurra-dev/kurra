import type { ReactNode } from "react";

// Every list screen designs its empty state explicitly — a brand-new
// tenant's default state is empty, not an edge case. See
// the functional design §4.
export function EmptyState({
  title,
  description,
  action,
}: {
  title: string;
  description: string;
  action?: ReactNode;
}) {
  return (
    <div className="flex flex-col items-center justify-center gap-3 rounded-[var(--radius)] border border-dashed border-border px-5 py-16 text-center text-text-muted">
      <h2 className="text-sm font-semibold text-text">{title}</h2>
      <p className="max-w-sm text-sm">{description}</p>
      {action}
    </div>
  );
}
