import { useState } from "react";
import { Link } from "@tanstack/react-router";

import { useAuth } from "@/lib/auth";
import { useAdvisories, type AdvisoriesFilter } from "@/lib/queries/advisories";
import { PageHeader } from "@/components/page-header";
import { EmptyState } from "@/components/empty-state";
import { LocalDateTime } from "@/components/local-time";
import { Badge } from "@/components/ui/badge";
import { EcosystemBadge } from "@/components/ecosystem-icon";
import { Button } from "@/components/ui/button";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Select,
  SelectTrigger,
  SelectValue,
  SelectContent,
  SelectItem,
} from "@/components/ui/select";
import {
  Table,
  TableHeader,
  TableBody,
  TableRow,
  TableHead,
  TableCell,
} from "@/components/ui/table";
import { GOVERNANCE_BADGE_VARIANT, SEVERITY_BADGE_VARIANT } from "./package-detail/format";

// SecurityAdvisories is the tenant-wide "every cached package/version
// with a known advisory" list — see
// the security advisories UI design. Visible to every tenant
// regardless of license (open question 2): raw advisory data has no
// kurra-side judgment or per-tenant cost to compute, the same "OSS-tier,
// ungated" call already made for the package-detail Vulnerabilities
// card. Only the Decision column's real content is enterprise-gated,
// via the same nil-field-when-unlicensed pattern
// ArtifactDetail.reputation already uses — no EnterprisePanel lock
// around the whole page.
//
// No decision-tab filter yet (governance.tsx's own tab pattern) —
// Decision isn't a server-side filterable column on this route today,
// and filtering only the currently-loaded page would misrepresent a
// paginated list. Worth adding once/if that's a real need.
const SEVERITIES = ["info", "low", "moderate", "high", "critical"] as const;

export function SecurityAdvisories() {
  const { me } = useAuth();
  const [ecosystem, setEcosystem] = useState<string>("");
  const [minSeverity, setMinSeverity] = useState<string>("");
  const filter: AdvisoriesFilter = {
    ecosystem: ecosystem || undefined,
    min_severity: minSeverity || undefined,
  };
  const advisories = useAdvisories(me.tenant.id, filter);
  const rows = advisories.data?.pages.flatMap((page) => page.data) ?? [];

  return (
    <div>
      <PageHeader
        title="Security advisories"
        subtitle="Cached packages with known npm advisories on file, across every version this tenant has pulled."
        level="panel"
      />

      <div className="mb-4 flex flex-wrap items-end gap-3">
        <div>
          <Label htmlFor="advisories-ecosystem" className="text-xs">
            Ecosystem
          </Label>
          {/* Only npm has any advisory data today — see
              internal/advisory's package doc — but the filter itself
              stays generic rather than hardcoding "npm" into the UI, so
              a future ecosystem's data just needs a new SelectItem
              here. */}
          <Select value={ecosystem || "all"} onValueChange={(v) => setEcosystem(v === "all" ? "" : v)}>
            <SelectTrigger id="advisories-ecosystem" className="w-[180px]">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="all">All ecosystems</SelectItem>
              <SelectItem value="npm">npm</SelectItem>
            </SelectContent>
          </Select>
        </div>
        <div>
          <Label htmlFor="advisories-min-severity" className="text-xs">
            Minimum severity
          </Label>
          <Select value={minSeverity || "any"} onValueChange={(v) => setMinSeverity(v === "any" ? "" : v)}>
            <SelectTrigger id="advisories-min-severity" className="w-[180px]">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="any">Any severity</SelectItem>
              {SEVERITIES.map((s) => (
                <SelectItem key={s} value={s}>
                  {s}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
      </div>

      {advisories.isLoading && <Skeleton className="h-64 w-full" />}

      {advisories.isError && (
        <EmptyState
          title="Couldn't load advisories"
          description="Something went wrong fetching this tenant's security advisories. Try refreshing the page."
        />
      )}

      {!advisories.isLoading && !advisories.isError && rows.length === 0 && (
        <EmptyState
          title="No known advisories"
          description="Nothing this tenant has cached currently has a known advisory on file."
        />
      )}

      {!advisories.isLoading && !advisories.isError && rows.length > 0 && (
        <>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Package</TableHead>
                <TableHead>Ecosystem</TableHead>
                <TableHead>Worst severity</TableHead>
                <TableHead>Advisories</TableHead>
                <TableHead>Decision</TableHead>
                <TableHead>Last checked</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {rows.map((r) => (
                <TableRow key={`${r.ecosystem}-${r.name}-${r.version}`}>
                  <TableCell className="font-mono text-xs">
                    <Link
                      to="/packages"
                      search={{ ecosystem: r.ecosystem, name: r.name, version: r.version }}
                      className="text-accent underline underline-offset-2 hover:text-accent-hover"
                    >
                      {r.name}@{r.version}
                    </Link>
                  </TableCell>
                  <TableCell>
                    <EcosystemBadge ecosystem={r.ecosystem} />
                  </TableCell>
                  <TableCell>
                    {r.worst_severity ? (
                      <Badge
                        variant={
                          SEVERITY_BADGE_VARIANT[r.worst_severity as keyof typeof SEVERITY_BADGE_VARIANT]
                        }
                      >
                        {r.worst_severity}
                      </Badge>
                    ) : (
                      "–"
                    )}
                  </TableCell>
                  <TableCell className="text-text-muted">{r.advisory_count}</TableCell>
                  <TableCell>
                    {r.decision ? (
                      <Badge variant={GOVERNANCE_BADGE_VARIANT[r.decision]}>{r.decision}</Badge>
                    ) : (
                      <span className="text-xs text-text-muted">Not evaluated</span>
                    )}
                  </TableCell>
                  <TableCell className="text-text-muted">
                    <LocalDateTime iso={r.checked_at} />
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>

          {advisories.hasNextPage && (
            <div className="mt-4 flex justify-center">
              <Button
                type="button"
                size="sm"
                variant="outline"
                onClick={() => advisories.fetchNextPage()}
                disabled={advisories.isFetchingNextPage}
              >
                {advisories.isFetchingNextPage ? "Loading…" : "Load more"}
              </Button>
            </div>
          )}
        </>
      )}
    </div>
  );
}
