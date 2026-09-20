import { useState } from "react";
import { Link } from "@tanstack/react-router";
import { toast } from "sonner";

import { useAuth } from "@/lib/auth";
import { useUpstreams } from "@/lib/queries/upstreams";
import { useEntitlements } from "@/lib/queries/org";
import { useTokens } from "@/lib/queries/tokens";
import {
  useAllowlistEntries,
  useAddAllowlistEntry,
  useRemoveAllowlistEntry,
  useTokenScopes,
  useAddTokenScope,
  useRemoveTokenScope,
} from "@/lib/queries/upstream-access";
import { PageHeader } from "@/components/page-header";
import { EmptyState } from "@/components/empty-state";
import { EnterprisePanel } from "@/components/enterprise-panel";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Select,
  SelectTrigger,
  SelectValue,
  SelectContent,
  SelectItem,
} from "@/components/ui/select";
import { Card, CardTitle, CardDescription } from "@/components/ui/card";
import {
  Table,
  TableHeader,
  TableBody,
  TableRow,
  TableHead,
  TableCell,
} from "@/components/ui/table";

// RegistryAccess.dc.html's own upstream picker lists every ecosystem
// (npm, pypi, docker, terraform...), but the real backend
// (enterprise/upstreamaccess) only ever attaches to oci_upstreams —
// Docker/Helm mirrors, via the same useUpstreams() Upstreams.tsx
// already uses. Every other ecosystem's Credentials has no access-
// control mechanism of its own yet — building that is a separate
// backend project (a credential_id column alongside upstream_id),
// flagged honestly rather than drawing controls that touch nothing.
export function RegistryAccess() {
  const { me } = useAuth();
  const entitlements = useEntitlements(me.organization.id);
  const upstreams = useUpstreams(me.tenant.id);
  const [selectedUpstreamID, setSelectedUpstreamID] = useState("");

  const effectiveUpstreamID = selectedUpstreamID || upstreams.data?.[0]?.id || "";
  const licensed = !!entitlements.data?.advanced_rbac;

  return (
    <div>
      <PageHeader
        title="Access"
        subtitle="Restrict which networks and which tokens are allowed to pull through a Docker/Helm mirror — set per upstream, not tenant-wide."
      />

      {upstreams.isLoading && <Skeleton className="h-40 w-full" />}

      {upstreams.data && upstreams.data.length === 0 && (
        <EmptyState
          title="No mirrors to restrict yet"
          description="Per-upstream access control applies to Docker/Helm mirrors — add one from Upstreams first."
          action={
            <Button asChild className="mt-1.5">
              <Link to="/upstreams/new">+ Add upstream</Link>
            </Button>
          }
        />
      )}

      {upstreams.data && upstreams.data.length > 0 && (
        <EnterprisePanel
          title="Upstream access control"
          description="Restrict which networks and which tokens are allowed to pull through a given upstream."
          unlocked={licensed}
          loading={entitlements.isLoading}
          upsell="Upgrade to restrict a specific upstream to an IP allowlist and/or a set of tokens."
        >
          <div className="mb-5 flex items-center gap-2">
            <Label htmlFor="upstream-select" className="text-xs text-text-muted">
              Upstream
            </Label>
            <Select value={effectiveUpstreamID} onValueChange={setSelectedUpstreamID}>
              <SelectTrigger id="upstream-select" className="min-w-64 max-w-sm">
                <SelectValue placeholder="Select an upstream" />
              </SelectTrigger>
              <SelectContent>
                {upstreams.data.map((u) => (
                  <SelectItem key={u.id} value={u.id}>
                    {u.ecosystem} — {u.hostname}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>

          {effectiveUpstreamID && (
            <div className="space-y-6">
              <AllowlistCard tenantID={me.tenant.id} upstreamID={effectiveUpstreamID} enabled={licensed} />
              <TokenScopesCard tenantID={me.tenant.id} upstreamID={effectiveUpstreamID} enabled={licensed} />
            </div>
          )}
        </EnterprisePanel>
      )}
    </div>
  );
}

function AllowlistCard({
  tenantID,
  upstreamID,
  enabled,
}: {
  tenantID: string;
  upstreamID: string;
  enabled: boolean;
}) {
  const entries = useAllowlistEntries(tenantID, upstreamID, enabled);
  const addEntry = useAddAllowlistEntry(tenantID, upstreamID);
  const removeEntry = useRemoveAllowlistEntry(tenantID, upstreamID);
  const [cidr, setCidr] = useState("");

  function handleAdd(e: React.FormEvent) {
    e.preventDefault();
    if (!cidr) return;
    addEntry.mutate(cidr, {
      onSuccess: () => setCidr(""),
      onError: (err) => toast.error(`Couldn't add allowlist entry: ${(err as Error).message}`),
    });
  }

  return (
    <Card>
      <CardTitle>IP allowlist</CardTitle>
      <CardDescription className="mb-3">
        If set, only requests to this upstream from a listed CIDR range are permitted — everything else is
        rejected before it reaches the real upstream.
      </CardDescription>

      {entries.isLoading && <Skeleton className="h-16 w-full" />}

      {entries.data && entries.data.length > 0 && (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>CIDR range</TableHead>
              <TableHead className="text-right">
                <span className="sr-only">Actions</span>
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {entries.data.map((e) => (
              <TableRow key={e.cidr}>
                <TableCell className="font-mono text-xs">{e.cidr}</TableCell>
                <TableCell className="text-right">
                  <Button
                    variant="outline"
                    size="sm"
                    disabled={removeEntry.isPending}
                    onClick={() =>
                      removeEntry.mutate(e.cidr, {
                        onError: (err) => toast.error(`Couldn't remove: ${(err as Error).message}`),
                      })
                    }
                  >
                    Remove
                  </Button>
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}

      <form onSubmit={handleAdd} className="mt-3 flex items-end gap-2">
        <div className="flex-1 space-y-1.5">
          <Label htmlFor="cidr-input" className="text-xs text-text-muted">
            CIDR range
          </Label>
          <Input
            id="cidr-input"
            value={cidr}
            onChange={(e) => setCidr(e.target.value)}
            placeholder="e.g. 203.0.113.0/24"
          />
        </div>
        <Button type="submit" disabled={addEntry.isPending || !cidr}>
          Add
        </Button>
      </form>
    </Card>
  );
}

function TokenScopesCard({
  tenantID,
  upstreamID,
  enabled,
}: {
  tenantID: string;
  upstreamID: string;
  enabled: boolean;
}) {
  const scopes = useTokenScopes(tenantID, upstreamID, enabled);
  const tokens = useTokens(tenantID);
  const addScope = useAddTokenScope(tenantID, upstreamID);
  const removeScope = useRemoveTokenScope(tenantID, upstreamID);
  const [tokenID, setTokenID] = useState("");

  const scopedTokenIDs = new Set((scopes.data ?? []).map((s) => s.token_id));
  const availableTokens = (tokens.data ?? []).filter((t) => !scopedTokenIDs.has(t.id));
  const tokenName = (id: string) => tokens.data?.find((t) => t.id === id)?.name ?? id;

  function handleAdd() {
    if (!tokenID) return;
    addScope.mutate(tokenID, {
      onSuccess: () => setTokenID(""),
      onError: (err) => toast.error(`Couldn't add token scope: ${(err as Error).message}`),
    });
  }

  return (
    <Card>
      <CardTitle>Token scopes</CardTitle>
      <CardDescription className="mb-3">
        Restrict this upstream to specific tokens — a token not listed here is refused even if its role would
        otherwise allow the pull. Leave empty to allow every token with access to this tenant.
      </CardDescription>

      {scopes.isLoading && <Skeleton className="h-16 w-full" />}

      {scopes.data && scopes.data.length > 0 && (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>Token</TableHead>
              <TableHead className="text-right">
                <span className="sr-only">Actions</span>
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {scopes.data.map((s) => (
              <TableRow key={s.token_id}>
                <TableCell className="font-mono text-xs">{tokenName(s.token_id)}</TableCell>
                <TableCell className="text-right">
                  <Button
                    variant="outline"
                    size="sm"
                    disabled={removeScope.isPending}
                    onClick={() =>
                      removeScope.mutate(s.token_id, {
                        onError: (err) => toast.error(`Couldn't remove: ${(err as Error).message}`),
                      })
                    }
                  >
                    Remove
                  </Button>
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}

      <div className="mt-3 flex items-end gap-2">
        <div className="flex-1 space-y-1.5">
          <Label htmlFor="token-select" className="text-xs text-text-muted">
            Token
          </Label>
          <Select value={tokenID} onValueChange={setTokenID}>
            <SelectTrigger id="token-select">
              <SelectValue placeholder="Select a tenant token…" />
            </SelectTrigger>
            <SelectContent>
              {availableTokens.map((t) => (
                <SelectItem key={t.id} value={t.id}>
                  {t.name}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
        <Button type="button" onClick={handleAdd} disabled={addScope.isPending || !tokenID}>
          Add
        </Button>
      </div>
    </Card>
  );
}
