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
import { EcosystemBadge } from "@/components/ecosystem-icon";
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

// overrideKey is the same composite identity used as React's row key —
// a GovernanceOverride has no single id field, so this is what
// selection state tracks by.
function overrideKey(o: GovernanceOverride): string {
  return `${o.ecosystem}-${o.name}-${o.version ?? ""}`;
}

export function Governance() {
  const { me } = useAuth();
  const entitlements = useEntitlements(me.organization.id);
  const overrides = useGovernanceOverrides(me.tenant.id);
  const setOverride = useSetGovernanceOverride(me.tenant.id);
  const clearOverride = useClearGovernanceOverride(me.tenant.id);
  const [tab, setTab] = useState<GovernanceDecision>("quarantine");
  const [selected, setSelected] = useState<Set<string>>(new Set());

  // Matches setOverrideHandler/clearOverrideHandler's own
  // RequireAdminPermission(rbac.PermissionGovernanceWrite) exactly — an
  // auditor (governance:read only) used to see working-looking Release/
  // Escalate buttons that would 403 on click.
  const canWrite = me.permissions.includes("governance:write");

  const all = overrides.data ?? [];
  const rows = all.filter((o) => o.decision === tab);
  // A denylist row with no set_by was an automated block (OSV match,
  // see enterprise/advisoryquarantine) — no manual override to clear,
  // so it gets neither a Release button nor a checkbox, rather than a
  // Release button that has nothing real to do.
  const selectableRows = rows.filter((o) => tab === "quarantine" || !!o.set_by);
  const selectableKeys = selectableRows.map(overrideKey);
  const allSelected =
    selectableKeys.length > 0 && selectableKeys.every((k) => selected.has(k));

  function toggleAll() {
    setSelected(allSelected ? new Set() : new Set(selectableKeys));
  }
  function toggleOne(key: string) {
    setSelected((prev) => {
      const next = new Set(prev);
      if (next.has(key)) next.delete(key);
      else next.add(key);
      return next;
    });
  }
  function switchTab(next: GovernanceDecision) {
    setTab(next);
    setSelected(new Set());
  }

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

  function releaseMany(targets: GovernanceOverride[]) {
    Promise.allSettled(
      targets.map((o) =>
        clearOverride.mutateAsync({
          ecosystem: o.ecosystem,
          name: o.name,
          version: o.version,
        }),
      ),
    ).then((outcomes) => {
      const failures = outcomes.filter((r) => r.status === "rejected").length;
      if (failures === 0) {
        toast.success(
          `Released ${targets.length} ${targets.length === 1 ? "artifact" : "artifacts"} back to allow`,
        );
      } else {
        toast.error(
          `Released ${targets.length - failures} of ${targets.length}; ${failures} failed`,
        );
      }
      setSelected(new Set());
    });
  }

  function escalateMany(targets: GovernanceOverride[]) {
    Promise.allSettled(
      targets.map((o) =>
        setOverride.mutateAsync({
          ecosystem: o.ecosystem,
          name: o.name,
          version: o.version,
          decision: "block",
          reason: o.reason,
        }),
      ),
    ).then((outcomes) => {
      const failures = outcomes.filter((r) => r.status === "rejected").length;
      if (failures === 0) {
        toast.success(
          `Escalated ${targets.length} ${targets.length === 1 ? "artifact" : "artifacts"} to denylist`,
        );
      } else {
        toast.error(
          `Escalated ${targets.length - failures} of ${targets.length}; ${failures} failed`,
        );
      }
      setSelected(new Set());
    });
  }

  return (
    <div>
      <PageHeader
        title="Governance"
        subtitle="Artifacts manually isolated or denylisted across this tenant."
        level="panel"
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
              onClick={() => switchTab(t.value)}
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
                ? "Artifacts held pending for manual review will show up here."
                : "Artifacts permanently denied show up here."
            }
          />
        )}

        {!overrides.isLoading && rows.length > 0 && (
          <>
            {canWrite && selected.size > 0 && (
              <div className="mb-3 flex items-center justify-between rounded-[var(--radius)] border border-border-strong bg-surface-alt px-3.5 py-2.5">
                <span className="text-sm font-medium text-text">
                  {selected.size} selected
                </span>
                <div className="flex items-center gap-2">
                  {tab === "quarantine" && (
                    <Button
                      variant="destructive"
                      size="sm"
                      disabled={setOverride.isPending}
                      onClick={() =>
                        escalateMany(
                          rows.filter((o) => selected.has(overrideKey(o))),
                        )
                      }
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
                    title="Release artifacts"
                    description={`${selected.size} ${selected.size === 1 ? "artifact" : "artifacts"} will be served again on ${selected.size === 1 ? "its" : "their"} next fetch.`}
                    confirmLabel="Release"
                    pending={clearOverride.isPending}
                    onConfirm={() =>
                      releaseMany(
                        rows.filter((o) => selected.has(overrideKey(o))),
                      )
                    }
                  />
                  <Button
                    variant="ghost"
                    size="sm"
                    onClick={() => setSelected(new Set())}
                  >
                    Cancel
                  </Button>
                </div>
              </div>
            )}

            <Table>
              <TableHeader>
                <TableRow>
                  {canWrite && (
                    <TableHead className="w-8">
                      <input
                        type="checkbox"
                        className="h-4 w-4 accent-accent"
                        aria-label={`Select all ${tab === "quarantine" ? "isolated" : "denylisted"} artifacts`}
                        checked={allSelected}
                        disabled={selectableKeys.length === 0}
                        onChange={toggleAll}
                      />
                    </TableHead>
                  )}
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
                {rows.map((o) => {
                  const key = overrideKey(o);
                  const automatedDenylist = tab === "block" && !o.set_by;
                  return (
                    <TableRow key={key}>
                      {canWrite && (
                        <TableCell>
                          {!automatedDenylist && (
                            <input
                              type="checkbox"
                              className="h-4 w-4 accent-accent"
                              aria-label={`Select ${o.name}`}
                              checked={selected.has(key)}
                              onChange={() => toggleOne(key)}
                            />
                          )}
                        </TableCell>
                      )}
                      <TableCell>
                        <EcosystemBadge ecosystem={o.ecosystem} />
                      </TableCell>
                      <TableCell className="font-mono text-xs">
                        <Link
                          to="/packages"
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
                        {o.reason || "–"}
                      </TableCell>
                      <TableCell className="text-text-muted">
                        {o.set_by || "–"}
                      </TableCell>
                      <TableCell className="text-text-muted">
                        <LocalDateTime iso={o.set_at} />
                      </TableCell>
                      <TableCell>
                        {canWrite && (
                          <div className="flex justify-end gap-2">
                            {automatedDenylist ? (
                              <span className="text-xs text-text-muted">
                                No manual override to clear
                              </span>
                            ) : (
                              <>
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
                                  title={`Release Artifact`}
                                  description={`The ${o.ecosystem} artifact ${o.name}${o.version ? ` (${o.version})` : ""} will be served again on its next fetch.`}
                                  confirmLabel="Release"
                                  pending={clearOverride.isPending}
                                  onConfirm={() => release(o)}
                                />
                              </>
                            )}
                          </div>
                        )}
                      </TableCell>
                    </TableRow>
                  );
                })}
              </TableBody>
            </Table>
          </>
        )}
      </EnterprisePanel>
    </div>
  );
}
