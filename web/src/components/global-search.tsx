import { useEffect, useRef, useState } from "react";
import { Link, useNavigate } from "@tanstack/react-router";
import { Search } from "lucide-react";

import { useAuth } from "@/lib/auth";
import { usePackages } from "@/lib/queries/packages";
import { applyQualifierKey, applyQualifierValue, parsePackageQuery, suggestQualifiers } from "@/lib/search-query";
import { cn } from "@/lib/utils";
import { Badge } from "@/components/ui/badge";
import { EcosystemBadge } from "@/components/ecosystem-icon";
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
  const inputRef = useRef<HTMLInputElement>(null);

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

  // Computed straight off the live (undebounced) value, not `debounced` —
  // it's a pure string match against a short in-memory list, cheap enough
  // to run on every keystroke, and the whole point is that a qualifier
  // hint appears as fast as GitHub's own "repo:"/"org:" suggestions do,
  // not lagging behind by DEBOUNCE_MS the way the real package query does.
  const suggestion = suggestQualifiers(value);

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

  // Applies a clicked qualifier suggestion and puts the caret back at the
  // end so the user can keep typing — setSelectionRange has to run after
  // the value update actually lands in the DOM, hence the rAF instead of
  // running it inline.
  function applySuggestion(next: string) {
    setValue(next);
    setOpen(true);
    requestAnimationFrame(() => {
      const el = inputRef.current;
      el?.focus();
      el?.setSelectionRange(next.length, next.length);
    });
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
        ref={inputRef}
        id="global-search"
        value={value}
        onChange={(next) => {
          setValue(next);
          setOpen(true);
        }}
        onSearch={runFullSearch}
        onFocus={() => setOpen(true)}
        onKeyDown={(e) => {
          if (e.key === "Escape") setOpen(false);
        }}
        placeholder="Search packages…"
        inputClassName="pl-9"
        autoFocus={autoFocus}
      />

      {open && (suggestion.kind !== "none" || trimmed.length > 0) && (
        <div
          role="listbox"
          aria-label="Matching packages"
          className="absolute left-0 right-0 top-full z-50 mt-1 max-h-80 overflow-y-auto rounded-[var(--radius)] border border-border-strong bg-surface py-1 shadow-lg"
        >
          {suggestion.kind === "keys" && (
            <div className={cn("py-1", trimmed.length > 0 && "border-b border-border")}>
              <p className="px-3 pb-1 pt-0.5 text-[10px] font-semibold uppercase tracking-wide text-text-faint">
                Filter by
              </p>
              {suggestion.matches.map((q) => (
                <button
                  key={q.key}
                  type="button"
                  role="option"
                  aria-selected={false}
                  onClick={() => applySuggestion(applyQualifierKey(value, q.key))}
                  className="flex w-full items-center justify-between gap-3 px-3 py-1.5 text-left text-sm hover:bg-surface-alt"
                >
                  <span className="shrink-0 font-mono text-xs font-semibold text-accent">
                    {q.key}:
                  </span>
                  <span className="truncate text-xs text-text-muted">{q.description}</span>
                </button>
              ))}
            </div>
          )}

          {suggestion.kind === "values" && (
            <div className={cn("py-1", trimmed.length > 0 && "border-b border-border")}>
              <p className="px-3 pb-1 pt-0.5 text-[10px] font-semibold uppercase tracking-wide text-text-faint">
                {suggestion.key}
              </p>
              {suggestion.matches.map((v) => (
                <button
                  key={v}
                  type="button"
                  role="option"
                  aria-selected={false}
                  onClick={() => applySuggestion(applyQualifierValue(value, v))}
                  className="flex w-full items-center gap-2 px-3 py-1.5 text-left text-sm hover:bg-surface-alt"
                >
                  {suggestion.key === "ecosystem" ? (
                    <EcosystemBadge ecosystem={v} />
                  ) : (
                    <Badge>{v}</Badge>
                  )}
                </button>
              ))}
            </div>
          )}

          {trimmed.length > 0 && (
            <>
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
                  <EcosystemBadge ecosystem={p.ecosystem} />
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
            </>
          )}
        </div>
      )}
    </div>
  );
}
