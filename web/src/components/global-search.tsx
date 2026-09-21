import { useEffect, useRef, useState } from "react";
import { Link, useNavigate } from "@tanstack/react-router";
import { Search } from "lucide-react";

import { useAuth } from "@/lib/auth";
import { usePackages } from "@/lib/queries/packages";
import { parsePackageQuery } from "@/lib/search-query";
import { cn } from "@/lib/utils";
import { Badge } from "@/components/ui/badge";
import { Label } from "@/components/ui/label";
import { SearchInput } from "@/components/search-input";

const DEBOUNCE_MS = 200;
const SUGGESTION_LIMIT = 6;

// GlobalSearch is the header's own quick-jump box (GitHub's top-nav
// search is the model) — a persistent way to reach a package from any
// screen, distinct from the Search page's own results list/facets
// (screens/package-browser.tsx), which this deliberately doesn't
// duplicate. Typing shows a live dropdown of matching packages (jump
// straight to one's detail page); Enter with nothing picked runs the
// same query as a full search, landing on /packages with the results
// list.
export function GlobalSearch({
  autoFocus,
  className,
}: {
  autoFocus?: boolean;
  className?: string;
}) {
  const { me } = useAuth();
  const navigate = useNavigate();
  const containerRef = useRef<HTMLDivElement>(null);

  const [value, setValue] = useState("");
  const [debounced, setDebounced] = useState("");
  const [open, setOpen] = useState(false);

  useEffect(() => {
    const handle = setTimeout(() => setDebounced(value), DEBOUNCE_MS);
    return () => clearTimeout(handle);
  }, [value]);

  const trimmed = debounced.trim();
  const filter = { ...parsePackageQuery(trimmed), limit: SUGGESTION_LIMIT };
  const packages = usePackages(me.tenant.id, filter, trimmed.length > 0);
  const results = packages.data?.pages[0]?.data ?? [];

  // Closes the dropdown on an outside click — a plain onBlur would fire
  // before a click on a result row registers (blur beats click in event
  // order), dismissing the dropdown before the navigation ever happens.
  useEffect(() => {
    if (!open) return;
    function onPointerDown(e: PointerEvent) {
      if (!containerRef.current?.contains(e.target as Node)) setOpen(false);
    }
    document.addEventListener("pointerdown", onPointerDown);
    return () => document.removeEventListener("pointerdown", onPointerDown);
  }, [open]);

  function runFullSearch(query: string) {
    setOpen(false);
    void navigate({ to: "/packages", search: { q: query || undefined } });
  }

  return (
    <div ref={containerRef} className={cn("relative", className)}>
      <Label htmlFor="global-search" className="sr-only">
        Search packages
      </Label>
      <Search
        className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-text-muted"
        aria-hidden="true"
      />
      <SearchInput
        id="global-search"
        value={value}
        onChange={(next) => {
          setValue(next);
          setOpen(true);
        }}
        onSearch={runFullSearch}
        onFocus={() => value.trim() && setOpen(true)}
        onKeyDown={(e) => {
          if (e.key === "Escape") setOpen(false);
        }}
        placeholder="Search packages…"
        inputClassName="pl-9"
        autoFocus={autoFocus}
      />

      {open && trimmed.length > 0 && (
        <div
          role="listbox"
          aria-label="Matching packages"
          className="absolute left-0 right-0 top-full z-50 mt-1 max-h-80 overflow-y-auto rounded-[var(--radius)] border border-border-strong bg-surface py-1 shadow-lg"
        >
          {packages.isLoading && (
            <p className="px-3 py-2 text-sm text-text-muted">Searching…</p>
          )}

          {!packages.isLoading && results.length === 0 && (
            <p className="px-3 py-2 text-sm text-text-muted">
              No matching packages.
            </p>
          )}

          {results.map((p) => (
            <Link
              key={`${p.ecosystem}-${p.name}`}
              role="option"
              aria-selected={false}
              to="/packages"
              search={{ ecosystem: p.ecosystem, name: p.name }}
              onClick={() => setOpen(false)}
              className="flex items-center gap-2 px-3 py-2 text-sm hover:bg-surface-alt"
            >
              <Badge>{p.ecosystem}</Badge>
              <span className="truncate font-mono text-xs font-semibold text-text">
                {p.name}
              </span>
            </Link>
          ))}

          <button
            type="button"
            onClick={() => runFullSearch(value)}
            className="block w-full border-t border-border px-3 py-2 text-left text-sm font-medium text-accent hover:bg-surface-alt"
          >
            See all results for &ldquo;{value}&rdquo;
          </button>
        </div>
      )}
    </div>
  );
}
