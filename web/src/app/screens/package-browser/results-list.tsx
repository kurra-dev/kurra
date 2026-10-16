import { Button } from "@/components/button";
import { EmptyState } from "@/components/empty-state";
import { List, ListItem } from "@/components/list";

import { useApiErrorCopy } from "../../lib/api-error-copy";
import type { PackageSummary } from "../../lib/types-packages";
import { rowId } from "./browser-state";
import { ecosystemLabel } from "./ecosystem-map";
import { EcosystemGlyphTile } from "./ecosystems";
import { usePackageBrowserMessages } from "./package-browser.messages";
import { RelativeTime } from "./relative-time";

export interface ResultsListProps {
  results: readonly PackageSummary[];
  status: "loading" | "error" | "ready";
  /** The failure behind `status: "error"`, used to explain it. */
  error?: unknown;
  onRetry?: () => void;
  selectedId?: string;
  onSelect: (pkg: PackageSummary) => void;
  hasNextPage: boolean;
  isFetchingNextPage: boolean;
  onLoadMore: () => void;
  onClear?: () => void;
}

/**
 * The results as a single-select list. Enter or a click opens a package; the arrow keys only move focus, so
 * browsing does not push a history entry per row. "Load more" pages by cursor, as web/ does.
 */
export function ResultsList({
  results,
  status,
  error,
  onRetry,
  selectedId,
  onSelect,
  hasNextPage,
  isFetchingNextPage,
  onLoadMore,
  onClear,
}: ResultsListProps) {
  const t = usePackageBrowserMessages();
  const errorCopy = useApiErrorCopy();
  const status_ =
    status === "error"
      ? ({
          status: "error",
          error: {
            message: (
              <>
                <b>{t.errorTitle}</b> {errorCopy(error).reason}
              </>
            ),
            onRetry,
          },
        } as const)
      : ({ status } as const);

  const footer =
    results.length === 0 || status !== "ready" ? undefined : hasNextPage ? (
      <div
        data-slot="package-browser-more"
        className="flex justify-center pt-4"
      >
        <Button onClick={onLoadMore} loading={isFetchingNextPage}>
          {isFetchingNextPage ? t.loadingMore : t.loadMore}
        </Button>
      </div>
    ) : (
      <p
        data-slot="package-browser-end"
        className="pt-4 text-center text-small text-fg-muted"
      >
        {t.allLoaded(results.length)}
      </p>
    );

  return (
    <List
      aria-label={t.resultsLabel}
      {...status_}
      density="compact"
      selectionMode="single"
      selected={selectedId ? [selectedId] : []}
      footer={footer}
      empty={
        <EmptyState
          variant="no-results"
          level={2}
          size="sm"
          title={t.emptyTitle}
          description={t.emptyDescription}
          action={
            onClear ? { label: t.clearSearch, onSelect: onClear } : undefined
          }
        />
      }
    >
      {results.map((p) => (
        <ListItem
          key={rowId(p)}
          id={rowId(p)}
          leading={<EcosystemGlyphTile ecosystem={p.ecosystem} />}
          glyphLabel={ecosystemLabel(p.ecosystem)}
          // One node, not an array: a facts array collapses to a "+1" button inside the option in narrow lists.
          secondary={
            <>
              {p.hosted ? (
                <>
                  {t.hostedRow} {t.separator}{" "}
                </>
              ) : null}
              {t.versionCount(p.version_count)} {t.separator}{" "}
              <RelativeTime iso={p.last_accessed_at} />
            </>
          }
          onSelect={() => onSelect(p)}
        >
          <span className="text-brand decoration-(length:--link-ul-w) underline-offset-2 group-hover/li:text-brand-hover group-hover/li:underline group-focus-visible/li:underline forced-colors:text-[LinkText] forced-colors:underline">
            {p.name}
          </span>
        </ListItem>
      ))}
    </List>
  );
}
