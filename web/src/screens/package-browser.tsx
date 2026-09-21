import { useState } from "react";
import { Link } from "@tanstack/react-router";

import { usePackages, useHasCachedArtifacts } from "@/lib/queries/packages";
import { useCredentials } from "@/lib/queries/credentials";
import { useBucket } from "@/lib/queries/bucket";
import { parsePackageQuery } from "@/lib/search-query";
import { useAuth } from "@/lib/auth";
import { APIError } from "@/lib/api";
import { cn } from "@/lib/utils";
import { utcTitle } from "@/components/local-time";
import { EmptyState } from "@/components/empty-state";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { PackageDetail } from "@/screens/package-detail";

// Same 9-ecosystem list/reasoning as sign-in.tsx's own ECOSYSTEMS — 8
// from the credential ecosystem enum plus terraform, which has its own
// provider-mirror protocol rather than a generic credential record.
const ECOSYSTEMS = [
  "npm",
  "pypi",
  "go",
  "cargo",
  "maven",
  "nuget",
  "docker",
  "helm",
  "terraform",
];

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

export interface PackageBrowserSelection {
  ecosystem?: string;
  name?: string;
  version?: string;
  path?: string;
}

// PackageBrowser is the permanent split-view Search screen
// (PackageSearch*.dc.html) — a results list (left) and an inline detail
// pane (right) on one route, replacing the old separate package-browser
// -> navigate -> package-detail flow. `selected`/`onVersionChange` are
// plain props, not a direct Route.useSearch() call, so this stays
// testable without a router in the loop — same split
// terraform-authorize.tsx and the old detail route already used; see
// routes/_authenticated.packages.index.tsx for the thin wrapper that
// supplies them from the real route.
export function PackageBrowser({
  selected,
  query = "",
  onVersionChange,
}: {
  selected?: PackageBrowserSelection;
  /** The active search text, e.g. from the header's GlobalSearch box — see routes/_authenticated.packages.index.tsx's `q` param. */
  query?: string;
  onVersionChange?: (version: string, path: string) => void;
}) {
  const { me } = useAuth();

  // Ecosystem facet pills (PackageSearch.dc.html's .facets row) are a UI
  // convenience over the same qualifier text a search already parses, not
  // a second, parallel filter mechanism — see the `filter` computation
  // below. Seeded from a deep-linked selection's ecosystem, so the pill
  // matching a linked package is already active.
  const [pillEcosystems, setPillEcosystems] = useState<Set<string>>(
    () => new Set(selected?.ecosystem ? [selected.ecosystem] : []),
  );

  const hasSelection = Boolean(selected?.ecosystem && selected?.name);
  // hasSearched gates the results list on/off: nothing's been typed into
  // the header's GlobalSearch box yet, so there's nothing to list. The
  // ecosystem pills only ever narrow an already-visible list (they're not
  // rendered until hasSearched is already true — see the render branch
  // below), so they don't factor in here. A direct link to a specific
  // package (hasSelection true, query still empty — e.g. governance.tsx's
  // own deep link) still renders the split pane regardless of this flag.
  const hasSearched = Boolean(query.trim());

  // The query text accepts GitHub-style qualifiers ("ecosystem:npm",
  // "-ecosystem:docker", "size:>10mb", ...) alongside plain text — see
  // lib/search-query.ts for the full syntax. Active facet pills win over
  // a typed "ecosystem:" qualifier (simplest, most-predictable rule:
  // "pills are on" always means something once any is clicked) but never
  // touch any other qualifier in the query.
  const parsed = parsePackageQuery(query);
  const filter = {
    ...parsed,
    ecosystem:
      pillEcosystems.size > 0
        ? [...pillEcosystems].join(",")
        : parsed.ecosystem,
  };
  const packages = usePackages(
    me.tenant.id,
    filter,
    hasSearched || hasSelection,
  );
  const results = packages.data?.pages.flatMap((page) => page.data) ?? [];

  function togglePill(eco: string) {
    setPillEcosystems((prev) => {
      const next = new Set(prev);
      if (next.has(eco)) next.delete(eco);
      else next.add(eco);
      return next;
    });
  }

  // Nothing searched yet and nothing deep-linked: the header's own
  // GlobalSearch box is this screen's only way in from here, so there's
  // no split pane, no left column, at all yet — just a centered prompt
  // (or the cold-start checklist for a tenant with nothing cached).
  if (!hasSearched && !hasSelection) {
    return (
      <div className="flex h-full items-center justify-center overflow-y-auto p-6">
        <UnselectedPane tenantID={me.tenant.id} />
      </div>
    );
  }

  return (
    <div className="flex h-full flex-col overflow-hidden lg:flex-row">
      <div
        className={
          hasSelection
            ? "flex max-h-[45vh] w-full shrink-0 flex-col border-b border-border lg:h-full lg:max-h-none lg:w-[340px] lg:border-b-0 lg:border-r"
            : "mx-auto flex h-full w-full max-w-2xl flex-col"
        }
      >
        <div className="shrink-0 border-b border-border p-3.5">
          <div className="flex flex-wrap gap-1.5">
            {ECOSYSTEMS.map((eco) => (
              <button
                key={eco}
                type="button"
                onClick={() => togglePill(eco)}
                aria-pressed={pillEcosystems.has(eco)}
                className={cn(
                  "rounded-full border px-2.5 py-1 text-[11px] font-semibold",
                  pillEcosystems.has(eco)
                    ? "border-accent bg-accent text-primary-foreground"
                    : "border-border-strong text-text-muted hover:bg-surface-alt",
                )}
              >
                {eco}
              </button>
            ))}
          </div>
        </div>

        <p
          role="status"
          aria-live="polite"
          className="shrink-0 px-3.5 py-2 text-xs text-text-muted"
        >
          {packages.isLoading
            ? "Searching…"
            : `${results.length} ${results.length === 1 ? "result" : "results"}${
                query.trim() ? ` for "${query.trim()}"` : ""
              }`}
        </p>

        <div className="flex-1 overflow-y-auto">
          {packages.isLoading && <Skeleton className="m-3.5 h-48" />}

          {!packages.isLoading && results.length === 0 && (
            <div className="p-3.5">
              <EmptyState
                title="No matching packages"
                description="No cached artifact matches that search."
              />
            </div>
          )}

          {results.map((p) => {
            const isSelected =
              p.ecosystem === selected?.ecosystem && p.name === selected?.name;
            return (
              <Link
                key={`${p.ecosystem}-${p.name}`}
                to="/packages"
                search={(prev) => ({
                  ...prev,
                  ecosystem: p.ecosystem,
                  name: p.name,
                  version: undefined,
                  path: undefined,
                })}
                className={cn(
                  "block border-b border-border px-3.5 py-2.5",
                  isSelected ? "bg-accent-soft" : "hover:bg-surface-alt",
                )}
              >
                <div className="flex items-center gap-2">
                  <Badge>{p.ecosystem}</Badge>
                  <span
                    className={cn(
                      "truncate font-mono text-xs font-semibold",
                      isSelected ? "text-accent" : "text-text",
                    )}
                  >
                    {p.name}
                  </span>
                </div>
                <div className="mt-0.5 pl-0.5 text-[10.5px] text-text-muted">
                  <span>
                    {p.version_count.toLocaleString()}{" "}
                    {p.version_count === 1 ? "version" : "versions"}
                  </span>{" "}
                  ·{" "}
                  <time
                    dateTime={p.last_accessed_at}
                    title={utcTitle(p.last_accessed_at, {
                      dateStyle: "medium",
                      timeStyle: "short",
                    })}
                  >
                    {timeAgo(p.last_accessed_at)}
                  </time>
                </div>
              </Link>
            );
          })}
        </div>

        {packages.hasNextPage && (
          <div className="shrink-0 border-t border-border p-2.5 text-center">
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
      </div>

      {hasSelection && (
        <div className="min-w-0 flex-1 overflow-y-auto p-6">
          <PackageDetail
            // Keyed on ecosystem+name, not version/path — the version
            // selector's default-selection effect only fires while its own
            // `selected` state is unset, so without a remount here it was
            // carrying over the previous package's stale version/path into
            // a newly-selected package (same PackageDetail instance across
            // clicks in the left list), landing useArtifact on a
            // version/path that doesn't exist for the new package and
            // showing "Not yet available" until the dropdown was touched
            // by hand. A version-only change should still reuse the
            // instance (that's the working case), so the key excludes it.
            key={`${selected!.ecosystem}-${selected!.name}`}
            params={{
              ecosystem: selected!.ecosystem!,
              name: selected!.name!,
              version: selected?.version,
              path: selected?.path,
            }}
            onVersionChange={onVersionChange}
          />
        </div>
      )}
    </div>
  );
}

// UnselectedPane is the right pane's content whenever no row is picked
// yet — either a quiet prompt (this tenant already has cached packages,
// per PackageSearchEmpty.dc.html's copy, minus its "Recently fetched"
// panel, deferred: it needs a tenant-wide sort-by-last-accessed the real
// search API doesn't support today) or the cold-start checklist
// (PackageSearchColdStart.dc.html) for a tenant with zero credentials
// configured — nothing to fetch through, so nothing will ever show up
// in the list on the left. The checklist only makes sense while the
// cache is actually empty: a tenant that already has cached artifacts
// (e.g. a credential was later removed) has clearly finished onboarding
// once, so it gets the quiet prompt instead, even if hasCredentials is
// false right now — hasAnyCachedArtifacts, not hasCredentials alone, is
// what decides "has this tenant been through onboarding."
function UnselectedPane({ tenantID }: { tenantID: string }) {
  const credentials = useCredentials(tenantID);
  const bucket = useBucket(tenantID);
  const hasAnyCachedArtifacts = useHasCachedArtifacts(tenantID);

  if (
    credentials.isLoading ||
    bucket.isLoading ||
    hasAnyCachedArtifacts.isLoading
  ) {
    return <Skeleton className="h-64 w-full" />;
  }

  const hasCredentials = (credentials.data?.length ?? 0) > 0;
  if (hasCredentials || hasAnyCachedArtifacts.data) {
    return (
      <p className="text-center text-sm text-text-muted">
        Search for a package above to get started.
      </p>
    );
  }

  // A 404 is the real "no bucket configured" signal (see useBucket's
  // doc) — anything else (including "no error at all," a real bucket)
  // counts as connected, matching bucket.tsx's own notConfigured logic
  // exactly rather than inventing a second interpretation of the same
  // query here.
  const bucketConnected = !(
    bucket.error instanceof APIError && bucket.error.status === 404
  );
  const doneCount = (bucketConnected ? 1 : 0) + (hasCredentials ? 1 : 0);

  return (
    <ColdStartChecklist
      tenantID={tenantID}
      bucketConnected={bucketConnected}
      hasCredentials={hasCredentials}
      doneCount={doneCount}
    />
  );
}

function ColdStartChecklist({
  tenantID,
  bucketConnected,
  hasCredentials,
  doneCount,
}: {
  tenantID: string;
  bucketConnected: boolean;
  hasCredentials: boolean;
  doneCount: number;
}) {
  return (
    <div className="mx-auto max-w-xl">
      <h1 className="mb-1.5 text-base font-bold text-text">
        Nothing to search yet
      </h1>
      <p className="mb-4 text-[12.5px] leading-relaxed text-text-muted">
        This tenant hasn't cached anything: there's no credential configured for
        any ecosystem yet, so there's nothing for kurra to fetch through. Two
        quick steps and this list fills in on its own as your team works.
      </p>

      <div className="mb-4 flex items-center gap-2.5">
        <div className="h-1.5 flex-1 overflow-hidden rounded-full bg-surface-alt">
          <div
            className="h-full bg-accent"
            style={{ width: `${(doneCount / 2) * 100}%` }}
          />
        </div>
        <span className="shrink-0 text-[11px] text-text-muted">
          {doneCount} of 2 required
        </span>
      </div>

      <div className="divide-y divide-border rounded-[var(--radius)] border border-border">
        <ChecklistRow
          done={bucketConnected}
          title="Connect object storage"
          description="Every cached byte lives in an S3-compatible bucket you control: nothing can be cached anywhere until one's connected."
          cta={{
            to: "/organization/tenants/$tenantId",
            params: { tenantId: tenantID },
            label: "Connect bucket",
          }}
        />
        <ChecklistRow
          done={hasCredentials}
          title="Add your first credential"
          description="Pick one ecosystem to start with: npm, PyPI, Docker, whatever your team pulls most. Add the rest later."
          cta={{ to: "/registry/credentials", label: "Add credential" }}
        />
        <ChecklistRow
          optional
          done={false}
          title="Add a user"
          description="You're the only member of this tenant right now."
          cta={{ to: "/access/users", label: "Add a user" }}
        />
      </div>
    </div>
  );
}

function ChecklistRow({
  done,
  optional,
  title,
  description,
  cta,
}: {
  done: boolean;
  optional?: boolean;
  title: string;
  description: string;
  cta:
    | {
        to: "/organization/tenants/$tenantId";
        params: { tenantId: string };
        label: string;
      }
    | {
        to: "/registry/credentials" | "/access/users";
        params?: undefined;
        label: string;
      };
}) {
  return (
    <div className="flex items-center gap-3.5 px-4 py-3">
      <span
        className={cn(
          "h-2 w-2 shrink-0 rounded-full",
          done ? "bg-success" : "border border-border-strong",
        )}
        aria-hidden="true"
      />
      <div className="min-w-0 flex-1">
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-[12.5px] font-semibold text-text">{title}</span>
          {optional && (
            <span className="text-[10px] font-semibold uppercase tracking-wide text-text-muted">
              Optional
            </span>
          )}
        </div>
        <p className="mt-0.5 text-[11.5px] text-text-muted">{description}</p>
      </div>
      <Button
        asChild
        size="sm"
        variant={optional ? "outline" : "default"}
        className="shrink-0"
      >
        <Link to={cta.to} params={cta.params}>
          {cta.label} →
        </Link>
      </Button>
    </div>
  );
}
