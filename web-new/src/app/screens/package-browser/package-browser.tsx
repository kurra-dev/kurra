import { useEffect, useRef, useState, type ReactElement } from "react";

import { Button } from "@/components/button";
import { QueryInput } from "@/components/query-input";
import { StickyScope } from "@/components/sticky-regions";
import { useAnnounce, useDelayedFlag, useMediaQuery } from "@/hooks";
import { cn } from "@/lib/utils";

import { useAuth } from "../../lib/auth";
import { useHasCachedArtifacts, usePackages } from "../../lib/queries/packages";
import {
  parsePackageQuery,
  selectedEcosystems,
  toggleEcosystemQualifier,
  usePackageQualifiers,
} from "../../lib/search-query";
import { PackageDetailPane } from "../package-detail";
import {
  browserMode,
  rowId,
  seedText,
  type PackageBrowserSelection,
} from "./browser-state";
import { UnselectedPane } from "./cold-start";
import { EcosystemFilterSelect, EcosystemFilters } from "./ecosystem-filters";
import { usePackageBrowserMessages } from "./package-browser.messages";
import { useFittingPlaceholder } from "./fit-placeholder";
import { ResultsList } from "./results-list";

export type { PackageBrowserSelection } from "./browser-state";

// From this viewport width the list and the detail scroll on their own (see the root's height rule below).
const SPLIT_QUERY = "(min-width: 1100px)";

/**
 * In the split view the detail is its own scroll container, so a table header inside it must stick to the top of
 * that container, not below the app top bar the way it does when the whole page scrolls. The detail is a sticky
 * scope only while it is the scroller.
 */
function DetailScroller({
  split,
  children,
}: {
  split: boolean;
  children: ReactElement;
}) {
  return split ? <StickyScope asChild>{children}</StickyScope> : children;
}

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
  const t = usePackageBrowserMessages();
  const qualifiers = usePackageQualifiers();
  const announce = useAnnounce();
  const splitView = useMediaQuery(SPLIT_QUERY);

  // The text is the single source of truth: the pills are derived from it and a click rewrites it. A deep
  // link to a package with no `q` seeds the text with that package's ecosystem until the first edit.
  const seed = seedText(query, selected);
  const [seeded, setSeeded] = useState(seed !== "");
  const text = seeded ? seed : query;
  const pills = new Set(selectedEcosystems(text));

  const mode = browserMode(text, selected);
  const cached = useHasCachedArtifacts(me.tenant.id, mode === "unselected");
  // Landing (nothing searched or picked, tenant has cached packages, or still finding out): the search and
  // pills sit together, centered. With nothing cached the cold-start checklist replaces the pills.
  const landing =
    mode === "unselected" && (cached.isLoading || cached.data === true);
  const packages = usePackages(
    me.tenant.id,
    parsePackageQuery(text),
    mode !== "unselected",
  );
  const results = packages.data?.pages.flatMap((page) => page.data) ?? [];
  const status = packages.isError
    ? "error"
    : packages.isLoading
      ? "loading"
      : "ready";

  // G-62: "Searching" only after the same 300ms delay as the skeleton; the line keeps its height meanwhile.
  const showSearching = useDelayedFlag(status === "loading");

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
  // (Back, a link, a pill), so a commit made here never resets it. Commits can outrun the URL (a chip removed
  // twice quickly), so each one is remembered until the URL shows it.
  const shown = useRef(text);
  const echoes = useRef<string[]>([]);
  const live = useRef(text); // what is in the field right now, committed or not
  const [fieldKey, setFieldKey] = useState(0);
  if (shown.current !== text) {
    shown.current = text;
    const at = echoes.current.indexOf(text);
    if (at >= 0) echoes.current.splice(0, at + 1);
    else {
      echoes.current = [];
      live.current = text;
      setFieldKey((k) => k + 1);
    }
  }
  const writeQuery = (q: string) => {
    setSeeded(false);
    onQueryChange?.(q.trim() || undefined);
  };
  const togglePill = (ecosystem: string) =>
    writeQuery(toggleEcosystemQualifier(live.current, ecosystem));
  const fieldHost = useRef<HTMLDivElement>(null);
  const placeholder = useFittingPlaceholder(fieldHost, [
    t.searchPlaceholder,
    t.searchPlaceholderShort,
  ]);
  const searchField = (
    <QueryInput
      key={fieldKey}
      variant="section"
      aria-label={t.searchLabel}
      name="q"
      qualifiers={qualifiers}
      placeholder={placeholder}
      defaultValue={text}
      onValueChange={(q) => {
        live.current = q;
      }}
      onCommit={(q) => {
        if (q.trim() !== shown.current) echoes.current.push(q.trim());
        live.current = q;
        writeQuery(q);
      }}
    />
  );

  const toggleMany = (ecosystems: readonly string[]) =>
    writeQuery(ecosystems.reduce(toggleEcosystemQualifier, live.current));

  const pillRow = <EcosystemFilters active={pills} onToggle={togglePill} />;

  const selectedId =
    selected?.ecosystem && selected.name
      ? rowId({ ecosystem: selected.ecosystem, name: selected.name })
      : undefined;
  const trimmed = text.trim();
  const clearAll = () => {
    writeQuery("");
  };

  const list = (
    <>
      {mode === "selected" ? (
        <div className="pt-4" />
      ) : (
        <div className="p-4">
          <EcosystemFilterSelect active={pills} onChange={toggleMany} />
        </div>
      )}
      <p
        data-slot="package-browser-count"
        className="min-h-6 px-4 pb-2 text-small text-fg-muted"
      >
        {status === "loading"
          ? showSearching
            ? t.searching
            : null
          : status === "ready" && results.length > 0
            ? t.resultCount(results.length, packages.hasNextPage)
            : null}
      </p>
      <div className="min-h-0 flex-1 overflow-y-auto px-4 pb-4">
        <ResultsList
          results={results}
          status={status}
          error={packages.error}
          onRetry={() => void packages.refetch()}
          selectedId={selectedId}
          onSelect={(p) => onSelect?.(p)}
          hasNextPage={packages.hasNextPage}
          isFetchingNextPage={packages.isFetchingNextPage}
          onLoadMore={() => void packages.fetchNextPage()}
          onClear={trimmed ? clearAll : undefined}
        />
      </div>
    </>
  );

  return (
    <div
      data-slot="package-browser"
      data-mode={mode}
      className={cn(
        "@container/x-package-browser flex h-full min-h-0 flex-col",
        // Split view: bound to the viewport so the list and the detail scroll on their own and "Load more" stays
        // in reach. 50px is the panel's padding and border (34) plus the content's bottom padding (16). Below
        // this width the page scrolls as a whole (list, then detail).
        mode === "selected" &&
          "min-[1100px]:h-[calc(100dvh-var(--topbar-h)-var(--safe-t)-50px)]",
      )}
    >
      <header
        data-slot="package-browser-search"
        className={
          landing
            ? "flex min-h-0 flex-1 flex-col overflow-y-auto p-6"
            : "shrink-0 border-b border-border-default p-4"
        }
      >
        <h1 className="sr-only">{t.pageTitle}</h1>
        <div
          className={
            landing
              ? "m-auto flex w-full max-w-form flex-col items-center gap-6"
              : "mx-auto w-full max-w-form"
          }
        >
          <div ref={fieldHost} className="w-full">
            {searchField}
          </div>
          {landing && (
            <div
              data-slot="package-browser-prompt"
              className="flex flex-col items-center gap-4"
            >
              {cached.data === true && pillRow}
              <p className="text-center text-body text-fg-muted">{t.prompt}</p>
            </div>
          )}
        </div>
      </header>

      {mode === "unselected" ? (
        landing ? null : (
          <div className="flex min-h-0 flex-1 items-center justify-center overflow-y-auto p-6">
            <UnselectedPane
              tenantID={me.tenant.id}
              tenantName={me.tenant.name}
              permissions={me.permissions}
            />
          </div>
        )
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
            <DetailScroller split={splitView}>
              <section
                aria-label={t.detailLabel}
                data-slot="package-browser-detail"
                className="min-w-0 flex-1 min-[1100px]:overflow-y-auto"
              >
                {/* The padding sits inside the scroller: padding on the scroller itself would leave a gap above a stuck table header. */}
                <div className="p-4">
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
                </div>
              </section>
            </DetailScroller>
          )}
        </div>
      )}
    </div>
  );
}
