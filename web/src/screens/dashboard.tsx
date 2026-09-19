import { Link } from "@tanstack/react-router";

import { useAuth } from "@/lib/auth";
import { useUpstreams } from "@/lib/queries/upstreams";
import { useTokens } from "@/lib/queries/tokens";
import { useTenantUsage } from "@/lib/queries/usage";
import { Card, CardTitle } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";

export function Dashboard() {
  const { me } = useAuth();
  const upstreams = useUpstreams(me.tenant.id);
  const tokens = useTokens(me.tenant.id);
  const usage = useTenantUsage(me.tenant.id);

  const totalRequests =
    usage.data?.reduce((sum, c) => sum + c.request_count, 0) ?? 0;
  const upstreamCount = upstreams.data?.length ?? 0;
  const maxUpstreams = me.tenant.max_upstreams;
  const pct =
    maxUpstreams > 0
      ? Math.min(100, Math.round((upstreamCount / maxUpstreams) * 100))
      : 0;

  return (
    <div>
      <h1 className="mb-1 text-xl font-semibold">Dashboard</h1>
      <p className="mb-6 text-sm text-text-muted">
        Overview for the {me.tenant.name} tenant.
      </p>

      <div className="grid grid-cols-1 gap-4 sm:grid-cols-3">
        <StatCard
          label="Upstreams configured"
          value={upstreamCount}
          loading={upstreams.isLoading}
          link={{ to: "/upstreams", label: "View upstreams" }}
        />
        <StatCard
          label="Active tokens"
          value={tokens.data?.length ?? 0}
          loading={tokens.isLoading}
          link={{ to: "/tokens", label: "Manage tokens" }}
        />
        <StatCard
          label="Total requests"
          value={totalRequests.toLocaleString()}
          loading={usage.isLoading}
          link={{ to: "/usage", label: "View usage" }}
        />
      </div>

      {maxUpstreams > 0 && (
        <Card className="mt-4">
          <CardTitle className="text-xs uppercase tracking-wide text-text-muted">
            Entitlement usage — upstreams
          </CardTitle>
          <div className="mt-2 flex items-baseline justify-between">
            <span className="text-sm">
              {upstreamCount} of {maxUpstreams} upstreams used
            </span>
          </div>
          <div className="mt-2.5 h-2 overflow-hidden rounded-full bg-surface-alt">
            <div className="h-full bg-accent" style={{ width: `${pct}%` }} />
          </div>
        </Card>
      )}
    </div>
  );
}

function StatCard({
  label,
  value,
  loading,
  link,
}: {
  label: string;
  value: number | string;
  loading: boolean;
  link: { to: "/upstreams" | "/tokens" | "/usage"; label: string };
}) {
  return (
    <Card>
      <div className="text-xs font-semibold uppercase tracking-wide text-text-muted">
        {label}
      </div>
      {loading ? (
        <Skeleton className="mt-2 h-8 w-16" />
      ) : (
        <div className="my-1.5 text-2xl font-bold">{value}</div>
      )}
      <Link
        to={link.to}
        className="text-sm text-accent underline underline-offset-2 hover:text-accent-hover"
      >
        {link.label} →
      </Link>
    </Card>
  );
}
