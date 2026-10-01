import { useState } from "react";
import { Link } from "@tanstack/react-router";
import { toast } from "sonner";
import { AlertTriangle, Database, Users } from "lucide-react";

import { useAuth } from "@/lib/auth";
import { useOrgTenants, useUpdateOrgTenant, useDeleteOrgTenant } from "@/lib/queries/org-tenants";
import { usePutTenantSettings } from "@/lib/queries/settings";
import { useSwitchTenant } from "@/lib/queries/tenant";
import { useEntitlements, useOrgSettings } from "@/lib/queries/org";
import { APIError } from "@/lib/api";
import { signOut } from "@/lib/auth";
import { useQueryClient } from "@tanstack/react-query";
import { CREDENTIALED_ECOSYSTEMS, type CredentialedEcosystem } from "@/lib/types";
import { PageHeader } from "@/components/page-header";
import { EmptyState } from "@/components/empty-state";
import { EffectiveSettingsForm } from "@/components/effective-settings-form";
import { OrgMemberPicker } from "@/components/org-member-picker";
import { TypeToConfirmDialog } from "@/components/type-to-confirm-dialog";
import { EnterprisePanel } from "@/components/enterprise-panel";
import {
  AdvisoryQuarantineSection,
  ADVISORY_QUARANTINE_SETTINGS_KEYS,
} from "@/components/advisory-quarantine-section";
import { Card, CardTitle, CardDescription } from "@/components/ui/card";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import { Skeleton } from "@/components/ui/skeleton";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { BucketScreen } from "@/screens/bucket";

// Fixed-upstream ecosystems only — docker/helm/apt/composer/rpm each already have
// their own tenant-configured-upstream table/UI (Upstreams screen), so
// an on/off switch here would just be a second, confusing way to reach
// the same "disable this ecosystem" concern for those five specifically
// (remove every upstream). npm/pypi/nuget/go/cargo/maven/rubygems have exactly
// one fixed public upstream apiece with no upstream row of their own at
// all — see isMultiUpstreamEcosystem's doc — so a settings-backed
// enable/disable switch (cache.IsEcosystemDisabled) is the only way to
// turn one off, and the only place that concept surfaces in the UI.
const FIXED_UPSTREAM_ECOSYSTEMS: CredentialedEcosystem[] = CREDENTIALED_ECOSYSTEMS.filter(
  (e) =>
    e !== "docker" &&
    e !== "helm" &&
    e !== "apt" &&
    e !== "composer" &&
    e !== "rpm",
);

// TenantSettings replaces the old per-row rename dialog + raw-JSON
// settings dialog + "+ Add member" dialog on Organization -> Tenants
// with one dedicated page per tenant, per the redesign this screen is
// for: real controls (toggles, inputs) instead of a JSON textarea,
// grouped into named sections rather than one undifferentiated blob.
//
// Rename/delete/grant-membership are org-scoped mutations (sameOrg, not
// SameAdminTenant — see internal/api/tenants.go's own docs) and work
// here for ANY tenant in the org, same as they already did as per-row
// actions. Object storage and the settings sections below General are
// different: bucket config and writing this tenant's own raw settings
// are gated tenant-scoped (SameAdminTenant) — only the tenant a session
// is actually signed into can call them — so those sections go
// read-only, with a prompt to switch in, for every other tenant in the
// list. Reading this tenant's raw settings still works for any tenant
// though: useOrgTenants already returns each tenant's own (unmerged)
// settings map, no extra request needed.
export function TenantSettings({ tenantID }: { tenantID: string }) {
  const { me } = useAuth();
  const queryClient = useQueryClient();
  const tenants = useOrgTenants(me.organization.id);
  const tenant = tenants.data?.find((t) => t.id === tenantID);
  const isOwn = tenantID === me.tenant.id;

  const updateTenant = useUpdateOrgTenant(me.organization.id);
  const deleteTenant = useDeleteOrgTenant(me.organization.id);
  const putSettings = usePutTenantSettings(tenantID, me.organization.id);
  const switchTenant = useSwitchTenant();
  const entitlements = useEntitlements(me.organization.id);
  const orgSettings = useOrgSettings(me.organization.id);

  const [name, setName] = useState("");
  const [nameError, setNameError] = useState<string | null>(null);

  if (tenants.isLoading) {
    return <Skeleton className="h-96 w-full" />;
  }
  if (!tenant) {
    return (
      <EmptyState
        title="Tenant not found"
        description="It may have been deleted, or belongs to a different organization."
      />
    );
  }

  const settings = tenant.settings ?? {};
  const currentName = name || tenant.name;

  function handleRename(e: React.FormEvent) {
    e.preventDefault();
    setNameError(null);
    if (!currentName.trim()) {
      setNameError("Name is required.");
      return;
    }
    updateTenant.mutate(
      { tenantID, name: currentName.trim() },
      {
        onSuccess: () => toast.success("Tenant renamed"),
        onError: (err) =>
          setNameError(err instanceof APIError ? err.message : "Couldn't rename tenant."),
      },
    );
  }

  function handleSwitch() {
    switchTenant.mutate(tenantID, {
      onSuccess: () => {
        window.location.href = "/dashboard/";
      },
      onError: (err) =>
        toast.error(
          err instanceof APIError ? err.message : "Couldn't switch tenants.",
        ),
    });
  }

  return (
    <div className="space-y-6">
      <PageHeader
        level="page"
        title={tenant.name}
        subtitle={`Tenant settings: ${tenant.slug}`}
        action={
          <Button asChild variant="outline">
            <Link to="/organization/tenants">← Back to Tenants</Link>
          </Button>
        }
      />

      {!isOwn && (
        <Alert variant="warning">
          <AlertTriangle aria-hidden="true" />
          <AlertDescription className="flex items-center justify-between gap-4">
            <span>
              You&apos;re viewing this tenant from {me.tenant.name}. Object
              storage and the settings sections below can only be changed
              while actually signed into {tenant.name}.
            </span>
            <Button
              size="sm"
              variant="outline"
              className="shrink-0"
              disabled={switchTenant.isPending}
              onClick={handleSwitch}
            >
              {switchTenant.isPending ? "Switching…" : `Switch to ${tenant.name}`}
            </Button>
          </AlertDescription>
        </Alert>
      )}

      <Card>
        <CardTitle>General</CardTitle>
        <CardDescription className="mb-3">Name and slug.</CardDescription>
        <form onSubmit={handleRename} className="flex items-end gap-3">
          <div className="flex-1 space-y-1.5">
            <Label htmlFor="tenant-name">Name</Label>
            <Input
              id="tenant-name"
              value={currentName}
              onChange={(e) => setName(e.target.value)}
            />
            {nameError && <p className="text-xs text-danger">{nameError}</p>}
          </div>
          <div className="space-y-1.5">
            <Label className="text-text-muted">Slug</Label>
            <p className="flex h-11 items-center font-mono text-xs text-text-muted">
              {tenant.slug}
            </p>
          </div>
          <Button type="submit" disabled={updateTenant.isPending}>
            {updateTenant.isPending ? "Saving…" : "Save"}
          </Button>
        </form>
      </Card>

      <Card>
        <CardTitle>Members</CardTitle>
        <CardDescription className="mb-3">
          Grant an existing org member access to this tenant.
        </CardDescription>
        <OrgMemberPicker orgID={me.organization.id} tenant={tenant} />
      </Card>

      <Card>
        <CardTitle>Ecosystem access</CardTitle>
        <CardDescription className="mb-3">
          Turn off an ecosystem tenant-wide until it&apos;s been reviewed:
          any request against it is rejected rather than fetched.
          Docker/Helm/Apt/Composer/RPM aren&apos;t listed here: remove their upstreams
          instead, on the Upstreams screen.
        </CardDescription>
        <EcosystemAccessSection
          settings={settings}
          isOwn={isOwn}
          onSave={(next) => putSettings.mutate(next)}
          saving={putSettings.isPending}
        />
      </Card>

      <EnterprisePanel
        title="Vulnerability enforcement"
        description="Automatically quarantine or block a pull based on known vulnerabilities — npm's own advisory feed, and OSV.dev for Cargo, Go, Maven and NuGet. Each source is tuned independently."
        unlocked={entitlements.data?.advisory_quarantine}
        loading={entitlements.isLoading || orgSettings.isLoading}
        upsell="Upgrade to automatically quarantine or block pulls with known vulnerabilities."
      >
        {!isOwn && (
          <p className="mb-3 text-xs text-text-muted">
            Read-only: switch into {tenant.name} to change these.
          </p>
        )}
        <AdvisoryQuarantineSection
          settings={settings}
          orgSettings={orgSettings.data ?? {}}
          onSave={(next) => {
            putSettings.mutate(next, {
              onError: (err) =>
                toast.error(
                  err instanceof APIError ? err.message : "Couldn't save settings.",
                ),
            });
          }}
          saving={putSettings.isPending}
          disabled={!isOwn}
        />
      </EnterprisePanel>

      <Card>
        <CardTitle>Advanced settings</CardTitle>
        <CardDescription className="mb-3">
          Every other tenant setting: see the architecture doc.
        </CardDescription>
        <EffectiveSettingsForm
          settings={settings}
          excludeKeys={["disabled_ecosystems", ...ADVISORY_QUARANTINE_SETTINGS_KEYS]}
          onSave={(next) => {
            putSettings.mutate(next, {
              onSuccess: () => toast.success("Settings saved"),
              onError: (err) =>
                toast.error(
                  err instanceof APIError ? err.message : "Couldn't save settings.",
                ),
            });
          }}
          saving={putSettings.isPending}
          disabled={!isOwn}
          disabledReason={
            isOwn
              ? undefined
              : `Read-only: switch into ${tenant.name} to change these.`
          }
        />
      </Card>

      <Card>
        <CardTitle>Object storage</CardTitle>
        <CardDescription className="mb-3">
          The S3-compatible bucket this tenant caches into.
        </CardDescription>
        {isOwn ? (
          <BucketScreen embedded />
        ) : (
          <p className="text-sm text-text-muted">
            Only viewable while signed into {tenant.name}: switch in above
            to see or change its bucket configuration.
          </p>
        )}
      </Card>

      <Card className="border-danger/40">
        <CardTitle>Danger Zone</CardTitle>
        <CardDescription className="mb-3">
          Permanently deletes the tenant and everything scoped under it.
        </CardDescription>
        <TypeToConfirmDialog
          trigger={<Button variant="destructive">Delete Tenant</Button>}
          title={`Delete ${tenant.name}?`}
          description={
            isOwn
              ? "This permanently deletes the tenant and everything scoped under it (your own current tenant). There is no undo, and you'll be signed out immediately."
              : "This permanently deletes the tenant and everything scoped under it. There is no undo."
          }
          impact={[
            {
              icon: <Database className="h-3.5 w-3.5" />,
              text: (
                <b className="text-text">
                  Every upstream, credential, and cached package
                </b>
              ),
            },
            {
              icon: <Users className="h-3.5 w-3.5" />,
              text: (
                <>
                  <b className="text-text">Every user&apos;s access</b> to{" "}
                  {tenant.name} specifically
                </>
              ),
            },
          ]}
          confirmWord={tenant.name}
          confirmLabel="Delete tenant"
          pending={deleteTenant.isPending}
          onConfirm={() =>
            deleteTenant.mutate(tenantID, {
              onSuccess: () => {
                if (isOwn) {
                  signOut(queryClient);
                } else {
                  toast.success(`Deleted ${tenant.name}`);
                }
              },
              onError: (err) =>
                toast.error(
                  err instanceof APIError ? err.message : "Couldn't delete tenant.",
                ),
            })
          }
        />
      </Card>
    </div>
  );
}

function EcosystemAccessSection({
  settings,
  isOwn,
  onSave,
  saving,
}: {
  settings: Record<string, unknown>;
  isOwn: boolean;
  onSave: (next: Record<string, unknown>) => void;
  saving: boolean;
}) {
  const disabledList = new Set(
    Array.isArray(settings.disabled_ecosystems)
      ? (settings.disabled_ecosystems as unknown[]).filter((v): v is string => typeof v === "string")
      : [],
  );

  function toggle(eco: string, enabled: boolean) {
    const next = new Set(disabledList);
    if (enabled) next.delete(eco);
    else next.add(eco);
    onSave({ ...settings, disabled_ecosystems: [...next] });
  }

  return (
    <div className="divide-y divide-border">
      {FIXED_UPSTREAM_ECOSYSTEMS.map((eco) => (
        <div key={eco} className="flex items-center justify-between gap-3 py-2.5 first:pt-0 last:pb-0">
          <span className="text-sm">{eco}</span>
          <div className="flex items-center gap-2.5">
            <Switch
              checked={!disabledList.has(eco)}
              onCheckedChange={(v) => toggle(eco, v)}
              disabled={!isOwn || saving}
              aria-label={`${eco} ${disabledList.has(eco) ? "disabled" : "enabled"}`}
            />
          </div>
        </div>
      ))}
    </div>
  );
}
