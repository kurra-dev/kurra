import { useEffect, useRef, useState } from "react";

import { Button } from "@/components/button";
import { SearchField } from "@/components/search-field";
import { useAnnounce } from "@/hooks";

import { APIError } from "../../lib/api";
import { useAuth } from "../../lib/auth";
import { usePackages } from "../../lib/queries/packages";
import { PackageDetailPane } from "../package-detail";
import {
  browserMode,
  buildFilter,
  rowId,
  type PackageBrowserSelection,
} from "./browser-state";
import { UnselectedPane } from "./cold-start";
import { EcosystemFilters } from "./ecosystem-filters";
import { packageBrowserMessages as t } from "./package-browser.messages";
import { useFittingPlaceholder } from "./fit-placeholder";
import { ResultsList } from "./results-list";

export type { PackageBrowserSelection } from "./browser-state";

export interface PackageBrowserProps {
  /** The package picked in the URL, if any (ecosystem + name make a selection). */
  selected?: PackageBrowserSelection;
  /** The committed search text (the route's `q`). */
  query?: string;
  /** A row was opened (click or Enter): the route pushes ecosystem/name and drops version/path. */
  onSelect?: (pkg: { ecosystem: string; name: string }) => void;
  /** The search field committed (Enter or clear): the route writes `q`, undefined when empty. */
  onQueryChange?: (query: string | undefined) => void;
  /** Stacked layout only: leave the detail and return to the results. */
  onClearSelection?: () => void;
  /** The detail pane switched version: the route replaces (not pushes) the URL. */
  onVersionChange?: (version: string, path: string) => void;
}

/**
 * The Search page: a results list (left) and the package detail pane (right) on one route. Plain props, not
 * Route.useSearch(), so it is testable without a router; routes/_authenticated.packages.index.tsx supplies them.
 * The detail pane is `PackageDetailPane` (see ./README.md).
 */
export function PackageBrowser({
  selected,
  query = "",
  onSelect,
  onQueryChange,
  onClearSelection,
  onVersionChange,
}: PackageBrowserProps) {
  const { me } = useAuth();
  const announce = useAnnounce();

  // Facet pills are local UI state seeded from a deep link's ecosystem (as in web/), so Back keeps them
  // while the route stays mounted.
  const [pills, setPills] = useState<ReadonlySet<string>>(
    () => new Set(selected?.ecosystem ? [selected.ecosystem] : []),
  );
  const togglePill = (ecosystem: string) =>
    setPills((prev) => {
      const next = new Set(prev);
      if (next.has(ecosystem)) next.delete(ecosystem);
      else next.add(ecosystem);
      return next;
    });

  const mode = browserMode(query, pills, selected);
  const packages = usePackages(
    me.tenant.id,
    buildFilter(query, pills),
    mode !== "unselected",
  );
  const results = packages.data?.pages.flatMap((page) => page.data) ?? [];
  const status = packages.isError
    ? "error"
    : packages.isLoading
      ? "loading"
      : "ready";

  // Announce the count politely once per distinct value; zero is announced by the empty state itself.
  const lastCount = useRef<number | null>(null);
  useEffect(() => {
    if (status !== "ready" || mode === "unselected") {
      lastCount.current = null;
      return;
    }
    if (results.length === 0 || lastCount.current === results.length) return;
    lastCount.current = results.length;
    announce(t.countAnnouncement(results.length), {
      politeness: "polite",
      key: "package-browser:count",
    });
  });

  // The field owns what is being typed. It is remounted only when the URL's query changes from outside
  // (Back, a link), so a commit made here never resets it.
  const committed = useRef(query);
  const [fieldKey, setFieldKey] = useState(0);
  if (committed.current !== query) {
    committed.current = query;
    setFieldKey((k) => k + 1);
  }
  const fieldHost = useRef<HTMLDivElement>(null);
  const placeholder = useFittingPlaceholder(fieldHost, [
    t.searchPlaceholder,
    t.searchPlaceholderShort,
  ]);
  const searchField = (
    <SearchField
      key={fieldKey}
      variant="section"
      aria-label={t.searchLabel}
      placeholder={placeholder}
      defaultQuery={query}
      onCommit={(q) => {
        committed.current = q;
        onQueryChange?.(q || undefined);
      }}
    />
  );

  const pillRow = <EcosystemFilters active={pills} onToggle={togglePill} />;

  const selectedId =
    selected?.ecosystem && selected.name
      ? rowId({ ecosystem: selected.ecosystem, name: selected.name })
      : undefined;
  const trimmed = query.trim();
  const clearAll = () => {
    setPills(new Set());
    onQueryChange?.(undefined);
  };

  const list = (
    <>
      <div className="flex flex-col gap-3 p-4">{pillRow}</div>
      <p
        data-slot="package-browser-count"
        className="px-4 pb-2 text-small text-fg-muted"
      >
        {status === "loading"
          ? t.searching
          : t.resultCount(results.length, trimmed)}
      </p>
      <div className="min-h-0 flex-1 overflow-y-auto px-4 pb-4">
        <ResultsList
          results={results}
          status={status}
          errorMessage={
            packages.error instanceof APIError
              ? packages.error.message
              : undefined
          }
          onRetry={() => void packages.refetch()}
          selectedId={selectedId}
          onSelect={(p) => onSelect?.(p)}
          hasNextPage={packages.hasNextPage}
          isFetchingNextPage={packages.isFetchingNextPage}
          onLoadMore={() => void packages.fetchNextPage()}
          onClear={trimmed || pills.size > 0 ? clearAll : undefined}
        />
      </div>
    </>
  );

  return (
    <div
      data-slot="package-browser"
      data-mode={mode}
      className={"@container/x-package-browser flex h-full min-h-0 flex-col"}
    >
      <header className="shrink-0 border-b border-border-default p-4">
        <h1 className="sr-only">{t.pageTitle}</h1>
        <div ref={fieldHost} className="mx-auto w-full max-w-form">
          {searchField}
        </div>
      </header>

      {mode === "unselected" ? (
        <div className="flex min-h-0 flex-1 items-center justify-center overflow-y-auto p-6">
          <UnselectedPane
            tenantID={me.tenant.id}
            tenantName={me.tenant.name}
            permissions={me.permissions}
            pills={pillRow}
          />
        </div>
      ) : (
        <div
          data-slot="package-browser-body"
          className="flex min-h-0 flex-1 flex-col @cq-lg/x-package-browser:flex-row"
        >
          <section
            aria-label={t.resultsLabel}
            data-slot="package-browser-list"
            className={
              mode === "selected"
                ? "hidden min-h-0 flex-col border-border-default @cq-lg/x-package-browser:flex @cq-lg/x-package-browser:w-master @cq-lg/x-package-browser:shrink-0 @cq-lg/x-package-browser:border-r"
                : "mx-auto flex min-h-0 w-full max-w-form flex-1 flex-col"
            }
          >
            {list}
          </section>

          {mode === "selected" && selected && (
            <section
              aria-label={t.detailLabel}
              data-slot="package-browser-detail"
              className="min-w-0 flex-1 overflow-y-auto p-4"
            >
              <Button
                variant="ghost"
                onClick={onClearSelection}
                className="mb-4 @cq-lg/x-package-browser:hidden"
              >
                {t.backToResults}
              </Button>
              {/* Keyed on ecosystem + name so a newly picked package starts fresh; a version change keeps the instance. */}
              <PackageDetailPane
                key={`${selected.ecosystem}:${selected.name}`}
                ecosystem={selected.ecosystem!}
                name={selected.name!}
                version={selected.version}
                path={selected.path}
                onVersionChange={onVersionChange}
              />
            </section>
          )}
        </div>
      )}
    </div>
  );
}
