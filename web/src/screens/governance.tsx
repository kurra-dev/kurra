import { useState } from "react";
import { Link } from "@tanstack/react-router";
import { toast } from "sonner";

import { useAuth } from "@/lib/auth";
import { useEntitlements } from "@/lib/queries/org";
import {
  useGovernanceOverrides,
  useSetGovernanceOverride,
  useClearGovernanceOverride,
} from "@/lib/queries/governance";
import type { GovernanceDecision, GovernanceOverride } from "@/lib/types";
import { PageHeader } from "@/components/page-header";
import { EmptyState } from "@/components/empty-state";
import { EnterprisePanel } from "@/components/enterprise-panel";
import { ConfirmDeleteDialog } from "@/components/confirm-delete-dialog";
import { LocalDateTime } from "@/components/local-time";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Table,
  TableHeader,
  TableBody,
  TableRow,
  TableHead,
  TableCell,
} from "@/components/ui/table";

// Isolate stays reversible/reviewable (Release, or Escalate once review
// confirms it's bad); Denylist is already the permanent decision, so it
// only ever offers Release (undoing a mistaken denylist) — see the
// product discussion this screen implements: enforcement itself doesn't
// distinguish the two (cache.go's gate/checkBlocklist), only this queue
// does, by giving Isolate somewhere to be reviewed from.
const TABS: { value: GovernanceDecision; label: string }[] = [
  { value: "quarantine", label: "Isolated" },
  { value: "block", label: "Denylisted" },
];

export function Governance() {
  const { me } = useAuth();
  const entitlements = useEntitlements(me.organization.id);
  const overrides = useGovernanceOverrides(me.tenant.id);
  const setOverride = useSetGovernanceOverride(me.tenant.id);
  const clearOverride = useClearGovernanceOverride(me.tenant.id);
  const [tab, setTab] = useState<GovernanceDecision>("quarantine");

  const all = overrides.data ?? [];
  const rows = all.filter((o) => o.decision === tab);

  function release(o: GovernanceOverride) {
    clearOverride.mutate(
      { ecosystem: o.ecosystem, name: o.name, version: o.version },
      {
        onSuccess: () => toast.success(`${o.name} released back to allow`),
        onError: (err) =>
          toast.error(`Couldn't release ${o.name}: ${(err as Error).message}`),
      },
    );
  }

  function escalate(o: GovernanceOverride) {
    setOverride.mutate(
      {
        ecosystem: o.ecosystem,
        name: o.name,
        version: o.version,
        decision: "block",
        reason: o.reason,
      },
      {
        onSuccess: () => toast.success(`${o.name} escalated to denylist`),
        onError: (err) =>
          toast.error(`Couldn't escalate ${o.name}: ${(err as Error).message}`),
      },
    );
  }

  return (
    <div>
      <PageHeader
        title="Governance"
        subtitle="Artifacts manually isolated or denylisted across this tenant."
      />

      <EnterprisePanel
        title="Manual overrides"
        description="Review isolated artifacts, release them back to allow, or escalate to a permanent denylist."
        unlocked={entitlements.data?.artifact_governance}
        loading={entitlements.isLoading}
        upsell="Upgrade to review and act on isolated/denylisted artifacts tenant-wide."
      >
        <div
          className="mb-4 flex gap-2"
          role="tablist"
          aria-label="Governance decision"
        >
          {TABS.map((t) => (
            <Button
              key={t.value}
              type="button"
              role="tab"
              aria-selected={tab === t.value}
              size="sm"
              variant={tab === t.value ? "default" : "outline"}
              onClick={() => setTab(t.value)}
            >
              {t.label} ({all.filter((o) => o.decision === t.value).length})
            </Button>
          ))}
        </div>

        {overrides.isLoading && <Skeleton className="h-48 w-full" />}

        {!overrides.isLoading && rows.length === 0 && (
          <EmptyState
            title={
              tab === "quarantine" ? "Nothing isolated" : "Nothing denylisted"
            }
            description={
              tab === "quarantine"
                ? "Artifacts held pending review show up here."
                : "Artifacts permanently denied show up here."
            }
          />
        )}

        {!overrides.isLoading && rows.length > 0 && (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Ecosystem</TableHead>
                <TableHead>Name</TableHead>
                <TableHead>Version</TableHead>
                <TableHead>Reason</TableHead>
                <TableHead>Set by</TableHead>
                <TableHead>Set at</TableHead>
                <TableHead>
                  <span className="sr-only">Actions</span>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {rows.map((o) => (
                <TableRow key={`${o.ecosystem}-${o.name}-${o.version ?? ""}`}>
                  <TableCell>
                    <Badge>{o.ecosystem}</Badge>
                  </TableCell>
                  <TableCell className="font-mono text-xs">
                    <Link
                      to="/packages/detail"
                      search={{
                        ecosystem: o.ecosystem,
                        name: o.name,
                        version: o.version,
                      }}
                      className="text-accent underline underline-offset-2 hover:text-accent-hover"
                    >
                      {o.name}
                    </Link>
                  </TableCell>
                  <TableCell className="text-text-muted">
                    {o.version || "all versions"}
                  </TableCell>
                  <TableCell
                    className="max-w-xs truncate text-text-muted"
                    title={o.reason}
                  >
                    {o.reason || "—"}
                  </TableCell>
                  <TableCell className="text-text-muted">
                    {o.set_by || "—"}
                  </TableCell>
                  <TableCell className="text-text-muted">
                    <LocalDateTime iso={o.set_at} />
                  </TableCell>
                  <TableCell>
                    <div className="flex justify-end gap-2">
                      {o.decision === "quarantine" && (
                        <Button
                          variant="destructive"
                          size="sm"
                          disabled={setOverride.isPending}
                          onClick={() => escalate(o)}
                        >
                          Escalate
                        </Button>
                      )}
                      <ConfirmDeleteDialog
                        trigger={
                          <Button variant="outline" size="sm">
                            Release
                          </Button>
                        }
                        title={`Release ${o.name}?`}
                        description={`${o.name}${o.version ? ` (${o.version})` : ""} will be served again on its next fetch.`}
                        confirmLabel="Release"
                        pending={clearOverride.isPending}
                        onConfirm={() => release(o)}
                      />
                    </div>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
      </EnterprisePanel>
    </div>
  );
}
