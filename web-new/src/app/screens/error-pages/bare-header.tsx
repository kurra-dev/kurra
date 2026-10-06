import { cn } from "@/lib/utils";

import { useErrorPagesMessages } from "./error-pages.messages";

/**
 * The logo for a page with no menu: the brand square and the product name, without a link (a bare canvas has
 * no navigation). Shared by the pre-authentication status pages and the sign-in page.
 */
export function BareHeader({ className }: { className?: string }) {
  const m = useErrorPagesMessages();
  return (
    <header className={cn("flex items-center gap-2 p-6", className)}>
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
