import { useState } from "react";
import { toast } from "sonner";

import { useAuth } from "@/lib/auth";
import { useArtifact, type ArtifactParams } from "@/lib/queries/packages";
import {
  useSetGovernanceOverride,
  useClearGovernanceOverride,
} from "@/lib/queries/governance";
import { useEntitlements } from "@/lib/queries/org";
import type { GovernanceDecision } from "@/lib/types";
import { PageHeader } from "@/components/page-header";
import { NotAvailableBanner } from "@/components/not-available-banner";
import { EnterprisePanel } from "@/components/enterprise-panel";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Card, CardTitle } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { ConfirmDeleteDialog } from "@/components/confirm-delete-dialog";

function ChecksumRow({ label, value }: { label: string; value: string }) {
  return (
    <div className="flex items-center justify-between gap-2 rounded-[var(--radius)] border border-border-strong bg-surface-alt px-3 py-2">
      <div className="min-w-0">
        <div className="text-[10px] font-semibold uppercase tracking-wide text-text-muted">
          {label}
        </div>
        <code className="block truncate font-mono text-xs">{value}</code>
      </div>
      <Button
        type="button"
        size="sm"
        variant="outline"
        onClick={() => {
          navigator.clipboard?.writeText(value);
          toast.success("Copied to clipboard");
        }}
      >
        Copy
      </Button>
    </div>
  );
}

const GOVERNANCE_BADGE_VARIANT = {
  allow: "success",
  block: "danger",
  quarantine: "outline",
} as const;

export function PackageDetail({ params }: { params: ArtifactParams }) {
  const { me } = useAuth();
  const artifact = useArtifact(me.tenant.id, params);
  const entitlements = useEntitlements(me.organization.id);
  const setOverride = useSetGovernanceOverride(me.tenant.id);
  const clearOverride = useClearGovernanceOverride(me.tenant.id);
  const [reason, setReason] = useState("");

  if (artifact.isLoading) {
    return <Skeleton className="h-64 w-full" />;
  }
  if (artifact.isError || !artifact.data) {
    return (
      <NotAvailableBanner reason="This artifact isn't in the cache — it may have been evicted, or never fetched." />
    );
  }

  const a = artifact.data;

  function applyDecision(decision: GovernanceDecision) {
    setOverride.mutate(
      { ecosystem: params.ecosystem, name: params.name, version: params.version, decision, reason },
      {
        onSuccess: () => {
          toast.success(decision === "block" ? "Artifact blacklisted" : "Artifact isolated");
          setReason("");
        },
        onError: (err) => toast.error(`Couldn't update governance: ${(err as Error).message}`),
      },
    );
  }

  return (
    <div>
      <PageHeader
        title={a.name}
        subtitle={`${a.ecosystem} · v${a.version}`}
        action={<Badge>{a.ecosystem}</Badge>}
      />

      <div className="grid gap-4 lg:grid-cols-2">
        <Card>
          <CardTitle className="mb-3">Metadata</CardTitle>
          <dl className="grid grid-cols-2 gap-3 text-sm">
            <div>
              <dt className="text-text-muted">Size</dt>
              <dd>{(a.size_bytes / 1024).toFixed(1)} KB</dd>
            </div>
            <div>
              <dt className="text-text-muted">Downloads</dt>
              <dd>{a.download_count.toLocaleString()}</dd>
            </div>
            <div>
              <dt className="text-text-muted">Cached</dt>
              <dd>{new Date(a.cached_at).toLocaleString()}</dd>
            </div>
            <div>
              <dt className="text-text-muted">Last accessed</dt>
              <dd>{new Date(a.last_accessed_at).toLocaleString()}</dd>
            </div>
          </dl>

          <div className="mt-4 space-y-2">
            <ChecksumRow label="sha256" value={a.checksums.sha256} />
            <ChecksumRow label="sha1" value={a.checksums.sha1} />
            <ChecksumRow label="sri" value={a.checksums.sri} />
          </div>
        </Card>

        <div className="space-y-4">
          <Card>
            <CardTitle className="mb-3">Vulnerabilities</CardTitle>
            <NotAvailableBanner reason={a.vulnerabilities.reason} />
          </Card>
          <Card>
            <CardTitle className="mb-3">Attestations</CardTitle>
            <NotAvailableBanner reason={a.attestations.reason} />
          </Card>
        </div>
      </div>

      <div className="mt-4">
        <EnterprisePanel
          title="Governance"
          description="Blacklist or isolate this artifact to stop it being served further."
          unlocked={entitlements.data?.artifact_governance}
          loading={entitlements.isLoading}
          upsell="Upgrade to block or quarantine individual artifacts."
        >
          <div className="flex items-center gap-2">
            <span className="text-sm text-text-muted">Status:</span>
            <Badge variant={GOVERNANCE_BADGE_VARIANT[a.governance.decision]}>
              {a.governance.decision}
            </Badge>
            {a.governance.reasons && a.governance.reasons.length > 0 && (
              <span className="text-sm text-text-muted">
                — {a.governance.reasons.join("; ")}
              </span>
            )}
          </div>

          {a.governance.decision === "allow" ? (
            <div className="mt-3 flex flex-wrap items-end gap-2">
              <div className="min-w-[200px] flex-1">
                <Label htmlFor="governance-reason" className="text-xs">
                  Reason
                </Label>
                <Input
                  id="governance-reason"
                  value={reason}
                  onChange={(e) => setReason(e.target.value)}
                  placeholder="Why is this being flagged?"
                />
              </div>
              <Button
                variant="destructive"
                size="sm"
                disabled={setOverride.isPending}
                onClick={() => applyDecision("block")}
              >
                Blacklist
              </Button>
              <Button
                variant="outline"
                size="sm"
                disabled={setOverride.isPending}
                onClick={() => applyDecision("quarantine")}
              >
                Isolate
              </Button>
            </div>
          ) : (
            <div className="mt-3">
              <ConfirmDeleteDialog
                trigger={
                  <Button variant="outline" size="sm">
                    Clear override
                  </Button>
                }
                title="Clear governance override"
                description={`This allows ${a.name} v${a.version} to be served again.`}
                confirmLabel="Clear"
                pending={clearOverride.isPending}
                onConfirm={() =>
                  clearOverride.mutate(
                    { ecosystem: params.ecosystem, name: params.name, version: params.version },
                    {
                      onSuccess: () => toast.success("Governance override cleared"),
                      onError: (err) =>
                        toast.error(`Couldn't clear override: ${(err as Error).message}`),
                    },
                  )
                }
              />
            </div>
          )}
        </EnterprisePanel>
      </div>
    </div>
  );
}
