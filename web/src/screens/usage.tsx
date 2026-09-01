import { useAuth } from "@/lib/auth";
import { useTenantUsage } from "@/lib/queries/usage";
import { useUpstreams } from "@/lib/queries/upstreams";
import { PageHeader } from "@/components/page-header";
import { Card, CardTitle } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Table,
  TableHeader,
  TableBody,
  TableRow,
  TableHead,
  TableCell,
} from "@/components/ui/table";

export function Usage() {
  const { me } = useAuth();
  const usage = useTenantUsage(me.tenant.id);
  const upstreams = useUpstreams(me.tenant.id);

  const upstreamCount = upstreams.data?.length ?? 0;
  const maxUpstreams = me.tenant.max_upstreams;
  const pct =
    maxUpstreams > 0
      ? Math.min(100, Math.round((upstreamCount / maxUpstreams) * 100))
      : 0;

  return (
    <div>
      <PageHeader
        title="Usage & entitlements"
        subtitle="How close this tenant is to its plan limits, and what it's actually using."
      />

      {maxUpstreams > 0 && (
        <Card className="mb-6 max-w-md">
          <CardTitle>Upstreams</CardTitle>
          <div className="mt-1 flex items-baseline justify-between text-sm">
            <span>
              {upstreamCount} of {maxUpstreams} used
            </span>
          </div>
          {/* Text equivalent alongside the bar, not color/fill alone — see
              the functional design §4.1's Usage & entitlements row. */}
          <div
            className="mt-2 h-2 overflow-hidden rounded-full bg-surface-alt"
            role="img"
            aria-label={`${upstreamCount} of ${maxUpstreams} upstreams used`}
          >
            <div className="h-full bg-accent" style={{ width: `${pct}%` }} />
          </div>
        </Card>
      )}

      <Card>
        <CardTitle className="mb-3">Requests by ecosystem</CardTitle>
        {usage.isLoading && <Skeleton className="h-32 w-full" />}
        {usage.data && usage.data.length === 0 && (
          <p className="text-sm text-text-muted">No traffic recorded yet.</p>
        )}
        {usage.data && usage.data.length > 0 && (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Ecosystem</TableHead>
                <TableHead>Requests</TableHead>
                <TableHead>Cache hits</TableHead>
                <TableHead>Bytes served</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {usage.data.map((c) => (
                <TableRow key={c.ecosystem}>
                  <TableCell>{c.ecosystem}</TableCell>
                  <TableCell>{c.request_count.toLocaleString()}</TableCell>
                  <TableCell>{c.cache_hit_count.toLocaleString()}</TableCell>
                  <TableCell>{formatBytes(c.bytes_served)}</TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
      </Card>
    </div>
  );
}

function formatBytes(n: number): string {
  if (n < 1024) return `${n} B`;
  const units = ["KB", "MB", "GB", "TB"];
  let value = n / 1024;
  let i = 0;
  while (value >= 1024 && i < units.length - 1) {
    value /= 1024;
    i++;
  }
  return `${value.toFixed(1)} ${units[i]}`;
}
