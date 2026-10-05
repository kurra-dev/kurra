import { useState } from "react";
import { toast } from "sonner";

import { useAuth } from "@/lib/auth";
import { APIError } from "@/lib/api";
import { ROLES, ROLE_LABELS } from "@/lib/types";
import {
  useTrustPolicies,
  useCreateTrustPolicy,
  useDeleteTrustPolicy,
} from "@/lib/queries/workload-identity";
import { useOrgTenants, useOrgMembers } from "@/lib/queries/org-tenants";
import { EmptyState } from "@/components/empty-state";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Table,
  TableHeader,
  TableBody,
  TableRow,
  TableHead,
  TableCell,
} from "@/components/ui/table";

// PROVIDERS are the CI providers enterprise/workloadidentity currently
// registers — see workloadidentity.Provider's doc for how another gets
// added later (a new Go Provider implementation, no redesign here
// beyond adding its entry to this list). Ref's shape differs per
// provider (GitHub Actions: "refs/heads/main"; GitLab CI/Buildkite/
// Bitbucket: bare "main") — refPlaceholder below reflects that so the
// form doesn't mislead whichever is selected. Two providers
// (Buildkite, Bitbucket Pipelines) have no actor claim at all and
// CircleCI's repository claim is a VCS URL rather than an "owner/repo"
// path — repositoryPlaceholder covers the latter; the missing-actor
// gap has no form-visible effect since Actor is audit-trail-only, not
// something a trust policy matches on.
const PROVIDERS = [
  { value: "github_actions", label: "GitHub Actions" },
  { value: "gitlab_ci", label: "GitLab CI/CD" },
  { value: "circleci", label: "CircleCI" },
  { value: "buildkite", label: "Buildkite" },
  { value: "bitbucket_pipelines", label: "Bitbucket Pipelines" },
] as const;

const PROVIDER_LABELS: Record<string, string> = Object.fromEntries(
  PROVIDERS.map((p) => [p.value, p.label]),
);

const BARE_REF_PROVIDERS = new Set([
  "gitlab_ci",
  "circleci",
  "buildkite",
  "bitbucket_pipelines",
]);

function refPlaceholder(provider: string): string {
  return BARE_REF_PROVIDERS.has(provider)
    ? "main or main-*"
    : "refs/heads/main or refs/heads/*";
}

function repositoryPlaceholder(provider: string): string {
  switch (provider) {
    case "buildkite":
      return "acme-inc/super-duper-app (organization/pipeline slug)";
    case "bitbucket_pipelines":
      return "{repository-uuid}";
    case "circleci":
      return "github.com/kurra-dev/repo or kurra-dev/*";
    default:
      return "kurra-dev/repo or kurra-dev/*";
  }
}

// WorkloadIdentityPanel is the UI for enterprise/workloadidentity — an
// organization's trust policies mapping a CI workload's asserted
// identity (repository/ref/environment, from whichever of the
// registered providers issued it) to a tenant + role it may exchange
// for a short-lived kurra token. See the workload identity design.
// Rendered only once the EnterprisePanel wrapping it
// (screens/org/index.tsx) has already unlocked, same "only mounts once
// licensed" pattern NetworkAllowlistPanel/SSOPanel use — no separate
// enabled gating needed here.
export function WorkloadIdentityPanel({ orgID }: { orgID: string }) {
  const { me } = useAuth();
  const policies = useTrustPolicies(orgID);
  const tenants = useOrgTenants(orgID);
  const orgMembers = useOrgMembers(orgID);
  const createPolicy = useCreateTrustPolicy(orgID);
  const deletePolicy = useDeleteTrustPolicy(orgID);

  const [provider, setProvider] = useState<string>(PROVIDERS[0].value);
  const [repository, setRepository] = useState("");
  const [ref, setRef] = useState("");
  const [environment, setEnvironment] = useState("");
  const [tenantID, setTenantID] = useState("");
  const [role, setRole] = useState<string>("member");
  const [error, setError] = useState<string | null>(null);

  const tenantName = (id: string) =>
    tenants.data?.find((t) => t.id === id)?.name ?? id;

  // A trust policy's created_by is the tenancy.User.ID of whichever
  // tenant-scoped identity the creating org admin was acting through —
  // there's no name anywhere for another org member (tenancy.User only
  // ever carries an email), so resolve via the org member list (each
  // member's email, fanned out across every tenant-scoped user id they
  // hold — same "flatten (email, [user_ids])" shape tokens.tsx's own
  // createdByLabel uses for a single tenant, just across the whole org
  // here since trust policies are org-scoped). The signed-in caller's
  // own OAuth-profile name/login is the one exception, same as there.
  const emailByUserID = new Map<string, string>();
  for (const member of orgMembers.data ?? []) {
    for (const t of member.tenants) {
      emailByUserID.set(t.user_id, member.email);
    }
  }
  function createdByLabel(userID: string): string {
    if (!userID) return "—";
    if (userID === me.user_id) return me.name || me.login || "You";
    return emailByUserID.get(userID) ?? "Unknown user";
  }

  function handleCreate(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    if (!tenantID) {
      setError("Select a tenant.");
      return;
    }
    createPolicy.mutate(
      {
        provider,
        repository: repository || undefined,
        ref: ref || undefined,
        environment: environment || undefined,
        tenant_id: tenantID,
        role,
      },
      {
        onSuccess: () => {
          setRepository("");
          setRef("");
          setEnvironment("");
        },
        onError: (err) =>
          setError(
            err instanceof APIError
              ? err.message
              : "Couldn't create trust policy.",
          ),
      },
    );
  }

  return (
    <div>
      {policies.isLoading && <Skeleton className="h-24 w-full" />}

      {policies.data && policies.data.length === 0 && (
        <EmptyState
          title="No trust policies configured"
          description="No CI workflow can exchange its identity token for a kurra token yet — add a policy below naming which repository/ref/environment maps to which tenant and role."
        />
      )}

      {policies.data && policies.data.length > 0 && (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>Provider</TableHead>
              <TableHead>Repository</TableHead>
              <TableHead>Ref</TableHead>
              <TableHead>Environment</TableHead>
              <TableHead>Tenant</TableHead>
              <TableHead>Role</TableHead>
              <TableHead>Created by</TableHead>
              <TableHead className="text-right">
                <span className="sr-only">Actions</span>
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {policies.data.map((p) => (
              <TableRow key={p.id}>
                <TableCell>
                  {PROVIDER_LABELS[p.provider] ?? p.provider}
                </TableCell>
                <TableCell className="font-mono text-xs">
                  {p.repository || "*"}
                </TableCell>
                <TableCell className="font-mono text-xs">
                  {p.ref || "*"}
                </TableCell>
                <TableCell className="text-text-muted">
                  {p.environment || "—"}
                </TableCell>
                <TableCell>{tenantName(p.tenant_id)}</TableCell>
                <TableCell>{ROLE_LABELS[p.role]}</TableCell>
                <TableCell className="text-text-muted">
                  {createdByLabel(p.created_by)}
                </TableCell>
                <TableCell className="text-right">
                  <Button
                    variant="outline"
                    size="sm"
                    disabled={deletePolicy.isPending}
                    onClick={() =>
                      deletePolicy.mutate(p.id, {
                        onError: (err) =>
                          toast.error(
                            err instanceof APIError
                              ? err.message
                              : "Couldn't remove trust policy.",
                          ),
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

      <form onSubmit={handleCreate} className="mt-3 space-y-3" noValidate>
        {error && (
          <Alert variant="destructive">
            <AlertDescription role="alert">{error}</AlertDescription>
          </Alert>
        )}
        <div className="flex flex-wrap items-end gap-2">
          <div className="flex w-44 flex-col gap-1.5">
            <Label htmlFor="wi-provider" className="text-xs text-text-muted">
              Provider
            </Label>
            <Select value={provider} onValueChange={setProvider}>
              <SelectTrigger id="wi-provider">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {PROVIDERS.map((p) => (
                  <SelectItem key={p.value} value={p.value}>
                    {p.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          <div className="flex flex-1 flex-col gap-1.5">
            <Label htmlFor="wi-repository" className="text-xs text-text-muted">
              Repository
            </Label>
            <Input
              id="wi-repository"
              value={repository}
              onChange={(e) => setRepository(e.target.value)}
              placeholder={repositoryPlaceholder(provider)}
            />
          </div>
          <div className="flex flex-1 flex-col gap-1.5">
            <Label htmlFor="wi-ref" className="text-xs text-text-muted">
              Ref
            </Label>
            <Input
              id="wi-ref"
              value={ref}
              onChange={(e) => setRef(e.target.value)}
              placeholder={refPlaceholder(provider)}
            />
          </div>
          <div className="flex flex-1 flex-col gap-1.5">
            <Label htmlFor="wi-environment" className="text-xs text-text-muted">
              Environment (optional)
            </Label>
            <Input
              id="wi-environment"
              value={environment}
              onChange={(e) => setEnvironment(e.target.value)}
              placeholder="prod"
            />
          </div>
        </div>
        <div className="flex flex-wrap items-end gap-2">
          <div className="flex w-52 flex-col gap-1.5">
            <Label htmlFor="wi-tenant" className="text-xs text-text-muted">
              Tenant
            </Label>
            <Select value={tenantID} onValueChange={setTenantID}>
              <SelectTrigger id="wi-tenant">
                <SelectValue
                  placeholder={
                    tenants.isLoading ? "Loading tenants…" : "Select a tenant…"
                  }
                />
              </SelectTrigger>
              <SelectContent>
                {(tenants.data ?? []).map((t) => (
                  <SelectItem key={t.id} value={t.id}>
                    {t.name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          {/* min-w-96 (not a plain fixed width): "Security manager:
              governance overrides and SBOM retry" is the longest role
              label — this needs to survive without wrapping mid-word,
              which a plain Select-fills-its-flex-share width can't
              guarantee at narrower panel widths. flex-shrink-0 means a
              too-narrow row wraps this whole field down to its own
              line (clean) rather than squeezing the box and wrapping
              the label text inside it (the bug this replaces). */}
          <div className="flex min-w-96 shrink-0 flex-col gap-1.5">
            <Label htmlFor="wi-role" className="text-xs text-text-muted">
              Role
            </Label>
            <Select value={role} onValueChange={setRole}>
              <SelectTrigger id="wi-role">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {ROLES.map((r) => (
                  <SelectItem key={r} value={r}>
                    {ROLE_LABELS[r]}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          <Button type="submit" disabled={createPolicy.isPending || !tenantID}>
            Add policy
          </Button>
        </div>
      </form>
    </div>
  );
}
