import { useState } from "react";
import { Link } from "@tanstack/react-router";

import { usePackages } from "@/lib/queries/packages";
import { parsePackageQuery } from "@/lib/search-query";
import { useAuth } from "@/lib/auth";
import { utcTitle } from "@/components/local-time";
import { PageHeader } from "@/components/page-header";
import { EmptyState } from "@/components/empty-state";
import { SearchInput } from "@/components/search-input";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Table,
  TableHeader,
  TableBody,
  TableRow,
  TableHead,
  TableCell,
} from "@/components/ui/table";

// timeAgo renders a relative timestamp for the "last fetched" column —
// coarse (minutes/hours/days), matching the wireframe's "2 minutes ago"
// style rather than a locale-formatted absolute time. The exact instant
// (UTC) is still available on hover — see the <time title=...> wrapper
// where this is used.
function timeAgo(iso: string): string {
  const seconds = Math.max(0, (Date.now() - new Date(iso).getTime()) / 1000);
  if (seconds < 60) return "just now";
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes} minute${minutes === 1 ? "" : "s"} ago`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours} hour${hours === 1 ? "" : "s"} ago`;
  const days = Math.floor(hours / 24);
  return `${days} day${days === 1 ? "" : "s"} ago`;
}

export function PackageBrowser() {
  const { me } = useAuth();
  // inputValue is what's on screen right now (updated every keystroke, so
  // chip highlighting reacts live); query is what was last actually
  // searched for (only advances on Enter — see SearchInput's onSearch).
  const [inputValue, setInputValue] = useState("");
  const [query, setQuery] = useState("");

  // The search box accepts GitHub-style qualifiers ("ecosystem:npm",
  // "-ecosystem:docker", "size:>10mb", ...) alongside plain text — see
  // lib/search-query.ts for the full syntax.
  const filter = parsePackageQuery(query);
  const packages = usePackages(me.tenant.id, filter);
  const results = packages.data?.pages.flatMap((page) => page.data) ?? [];

  return (
    <div>
      <PageHeader
        title="Package browser"
        subtitle="Is this package already mirrored, and how many versions?"
      />

      <div className="mb-1 max-w-md">
        <Label htmlFor="package-search" className="sr-only">
          Search packages
        </Label>
        <SearchInput
          id="package-search"
          placeholder='Search packages… try "ecosystem:npm" or "size:>10mb", then Enter'
          value={inputValue}
          onChange={setInputValue}
          onSearch={setQuery}
        />
      </div>
      <p className="mb-4 text-xs text-text-muted">
        Press Enter to search. Qualifiers: ecosystem, version, platform, path, upstream, sha,
        size, downloads, cached, accessed, stale — prefix with "-" to exclude, e.g.
        "-ecosystem:docker".
      </p>

      {/* Live region: result count announced as the user types — see
          the functional design §4.1's Package browser row. */}
      <p
        role="status"
        aria-live="polite"
        className="mb-2 text-xs text-text-muted"
      >
        {packages.isLoading
          ? "Searching…"
          : `${results.length} ${results.length === 1 ? "result" : "results"}`}
      </p>

      {packages.isLoading && <Skeleton className="h-48 w-full" />}

      {!packages.isLoading && results.length === 0 && (
        <EmptyState
          title={query ? "No matching packages" : "Nothing cached yet"}
          description={
            query
              ? "No cached artifact matches that search."
              : "Once a client fetches a package through kurra, it shows up here."
          }
        />
      )}

      {!packages.isLoading && results.length > 0 && (
        <>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Ecosystem</TableHead>
                <TableHead>Name</TableHead>
                <TableHead>Versions</TableHead>
                <TableHead>Last fetched</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {results.map((p) => (
                <TableRow key={`${p.ecosystem}-${p.name}`}>
                  <TableCell>
                    <Badge>{p.ecosystem}</Badge>
                  </TableCell>
                  <TableCell className="font-mono text-xs">
                    <Link
                      to="/packages/detail"
                      search={{ ecosystem: p.ecosystem, name: p.name }}
                      className="text-accent underline underline-offset-2 hover:text-accent-hover"
                    >
                      {p.name}
                    </Link>
                  </TableCell>
                  <TableCell>
                    {p.version_count.toLocaleString()}{" "}
                    {p.version_count === 1 ? "version" : "versions"}
                  </TableCell>
                  <TableCell className="text-text-muted">
                    <time
                      dateTime={p.last_accessed_at}
                      title={utcTitle(p.last_accessed_at, { dateStyle: "medium", timeStyle: "short" })}
                    >
                      {timeAgo(p.last_accessed_at)}
                    </time>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>

          {packages.hasNextPage && (
            <div className="mt-4 flex justify-center">
              <Button
                variant="outline"
                size="sm"
                onClick={() => packages.fetchNextPage()}
                disabled={packages.isFetchingNextPage}
              >
                {packages.isFetchingNextPage ? "Loading…" : "Load more"}
              </Button>
            </div>
          )}
        </>
      )}
    </div>
  );
}
