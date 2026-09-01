import { useMemo, useState } from "react";

import { PageHeader } from "@/components/page-header";
import { ProposedBanner } from "@/components/proposed-banner";
import { Badge } from "@/components/ui/badge";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Table,
  TableHeader,
  TableBody,
  TableRow,
  TableHead,
  TableCell,
} from "@/components/ui/table";

// Mock — router.go's admin API has no search/list-cached-artifacts
// route; the ecosystem routes are fetch-through, not a queryable index.
// See the functional design §3.7. This exists at wireframe fidelity, not
// wired to anything real.
const MOCK_PACKAGES = [
  {
    ecosystem: "npm",
    name: "left-pad",
    version: "1.3.0",
    lastFetched: "2 minutes ago",
  },
  {
    ecosystem: "PyPI",
    name: "requests",
    version: "2.32.3",
    lastFetched: "11 minutes ago",
  },
  {
    ecosystem: "Docker",
    name: "library/nginx",
    version: "1.27",
    lastFetched: "1 hour ago",
  },
  {
    ecosystem: "Go",
    name: "github.com/spf13/cobra",
    version: "v1.8.1",
    lastFetched: "3 hours ago",
  },
  {
    ecosystem: "Cargo",
    name: "serde",
    version: "1.0.210",
    lastFetched: "5 hours ago",
  },
  {
    ecosystem: "Maven",
    name: "org.slf4j:slf4j-api",
    version: "2.0.16",
    lastFetched: "yesterday",
  },
];

export function PackageBrowser() {
  const [query, setQuery] = useState("");

  const results = useMemo(
    () =>
      MOCK_PACKAGES.filter(
        (p) =>
          query === "" || p.name.toLowerCase().includes(query.toLowerCase()),
      ),
    [query],
  );

  return (
    <div>
      <PageHeader
        title="Package browser"
        subtitle="Is this package already mirrored, and which version?"
      />

      <ProposedBanner>
        There&apos;s no search/list-cached-artifacts route today — the ecosystem
        routes are fetch-through, not a queryable index. Results below are
        illustrative sample data, not a live search.
      </ProposedBanner>

      <div className="mb-4 max-w-md">
        <Label htmlFor="package-search" className="sr-only">
          Search packages
        </Label>
        <Input
          id="package-search"
          placeholder="Search packages…"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
        />
      </div>

      {/* Live region: result count announced as the user types — see
          the functional design §4.1's Package browser row. */}
      <p
        role="status"
        aria-live="polite"
        className="mb-2 text-xs text-text-muted"
      >
        {results.length} {results.length === 1 ? "result" : "results"}
      </p>

      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>Ecosystem</TableHead>
            <TableHead>Name</TableHead>
            <TableHead>Version</TableHead>
            <TableHead>Last fetched</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {results.map((p) => (
            <TableRow key={`${p.ecosystem}-${p.name}`}>
              <TableCell>
                <Badge>{p.ecosystem}</Badge>
              </TableCell>
              <TableCell className="font-mono text-xs">{p.name}</TableCell>
              <TableCell>{p.version}</TableCell>
              <TableCell className="text-text-muted">{p.lastFetched}</TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </div>
  );
}
