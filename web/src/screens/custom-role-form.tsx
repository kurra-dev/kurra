import { useEffect, useState } from "react";
import { useNavigate } from "@tanstack/react-router";
import { toast } from "sonner";

import { useAuth } from "@/lib/auth";
import { useEntitlements } from "@/lib/queries/org";
import {
  usePermissions,
  useRole,
  useRoles,
  useCreateRole,
  useUpdateRole,
} from "@/lib/queries/roles";
import {
  groupPermissions,
  ENTERPRISE_KEYS,
  ORG_SCOPED_KEYS,
} from "@/lib/permission-groups";
import { APIError } from "@/lib/api";
import { PageHeader } from "@/components/page-header";
import { EnterprisePanel } from "@/components/enterprise-panel";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import { Alert, AlertDescription } from "@/components/ui/alert";
import {
  Select,
  SelectTrigger,
  SelectValue,
  SelectContent,
  SelectItem,
} from "@/components/ui/select";

// Create/edit — matches CustomRoleForm.dc.html. Every checkbox comes
// from the real GET /permissions catalog (usePermissions), grouped
// client-side (lib/permission-groups.ts) into the same six fieldsets the
// wireframe worked out; nothing here invents a permission the API
// doesn't actually enforce. roleId absent means create; present means
// edit — resolved via useRole rather than assumed already warm in the
// list's cache, since this screen is directly reachable by URL.
export function CustomRoleForm({ roleId }: { roleId?: string }) {
  const { me } = useAuth();
  const canWrite = me.permissions.includes("roles:write");
  const navigate = useNavigate();
  const isEdit = !!roleId;

  const entitlements = useEntitlements(me.organization.id);
  const licensed = !!entitlements.data?.custom_roles;
  const permissions = usePermissions();
  const existing = useRole(me.tenant.id, roleId ?? "");
  // Only needed for the create-mode "Start from" template picker below —
  // sourced from the same list custom-roles.tsx already fetches, not a
  // second round trip on that screen.
  const roles = useRoles(me.tenant.id, licensed && !isEdit);
  const systemRoles = (roles.data ?? []).filter((r) => r.is_system);
  const createRole = useCreateRole(me.tenant.id);
  const updateRole = useUpdateRole(me.tenant.id);

  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [error, setError] = useState<string | null>(null);
  const [initialized, setInitialized] = useState(false);

  // Prefills once the existing role loads — guarded by `initialized` so
  // a later refetch (e.g. after Save) doesn't stomp on in-progress edits.
  useEffect(() => {
    if (isEdit && existing.data && !initialized) {
      setName(existing.data.name);
      setDescription(existing.data.description ?? "");
      setSelected(new Set(existing.data.permissions));
      setInitialized(true);
    }
  }, [isEdit, existing.data, initialized]);

  const catalog = permissions.data ?? [];
  const groups = groupPermissions(catalog);
  const saving = createRole.isPending || updateRole.isPending;
  const loading = isEdit
    ? existing.isLoading || permissions.isLoading
    : permissions.isLoading;

  function togglePermission(key: string) {
    setSelected((prev) => {
      const next = new Set(prev);
      if (next.has(key)) next.delete(key);
      else next.add(key);
      return next;
    });
  }

  // "Start from" a system role's baseline (CreateCustomRole.dc.html) —
  // filtered through the same ORG_SCOPED_KEYS exclusion the rendered
  // catalog already uses, so a template never pre-selects a permission
  // that has no checkbox to un-select it with.
  function applyTemplate(roleName: string) {
    if (roleName === "__blank__") {
      setSelected(new Set());
      return;
    }
    const template = systemRoles.find((r) => r.name === roleName);
    if (!template) return;
    setSelected(
      new Set(template.permissions.filter((k) => !ORG_SCOPED_KEYS.has(k))),
    );
  }

  function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    if (!name.trim()) {
      setError("Name is required.");
      return;
    }
    const body = {
      name: name.trim(),
      description: description.trim() || undefined,
      permissions: Array.from(selected),
    };
    const onError = (err: unknown) =>
      setError(err instanceof APIError ? err.message : "Couldn't save role.");
    const onSuccess = () => {
      toast.success(isEdit ? `Saved ${body.name}` : `Created ${body.name}`);
      navigate({ to: "/access/rbac/roles" });
    };
    if (isEdit && roleId) {
      updateRole.mutate({ roleID: roleId, ...body }, { onSuccess, onError });
    } else {
      createRole.mutate(body, { onSuccess, onError });
    }
  }

  const isImmutable = isEdit && !!existing.data?.is_system;
  const notFound = isEdit && existing.isError;

  return (
    <div>
      <PageHeader
        level="panel"
        title={
          isEdit
            ? `Edit role${existing.data ? ` — ${existing.data.name}` : ""}`
            : "Create custom role"
        }
        subtitle="Choose exactly what this role can do. Every permission below comes straight from GET /permissions — nothing here is invented past what the API actually enforces."
      />

      <EnterprisePanel
        title="Custom roles"
        description="Create, name, and define this tenant's own bundle of permissions."
        unlocked={licensed}
        loading={entitlements.isLoading}
        upsell="Upgrade to create, edit, and delete this tenant's own roles from the full permission catalog."
      >
        {notFound && (
          <Alert variant="destructive">
            <AlertDescription role="alert">
              This role doesn&apos;t exist, or belongs to another tenant.
            </AlertDescription>
          </Alert>
        )}

        {isImmutable && (
          <Alert variant="destructive">
            <AlertDescription role="alert">
              System roles are immutable — &quot;{existing.data?.name}&quot;
              can&apos;t be edited or deleted at any license tier.
            </AlertDescription>
          </Alert>
        )}

        {!canWrite && (
          <Alert variant="destructive">
            <AlertDescription role="alert">
              You don&apos;t have permission to{" "}
              {isEdit ? "edit" : "create"} custom roles.
            </AlertDescription>
          </Alert>
        )}

        {loading && <Skeleton className="h-96 w-full" />}

        {!loading && !notFound && !isImmutable && canWrite && (
          <form onSubmit={handleSubmit} noValidate>
            {error && (
              <Alert variant="destructive" className="mb-4">
                <AlertDescription role="alert">{error}</AlertDescription>
              </Alert>
            )}

            <div className="grid gap-6 lg:grid-cols-[1fr_280px]">
              <div className="min-w-0 space-y-5">
                <div className="grid gap-4 sm:grid-cols-2">
                  <div className="space-y-1.5">
                    <Label htmlFor="role-name">
                      Name{" "}
                      <span className="font-normal text-text-muted">
                        Required
                      </span>
                    </Label>
                    <Input
                      id="role-name"
                      value={name}
                      onChange={(e) => setName(e.target.value)}
                      placeholder="e.g. Deploy Bot"
                    />
                  </div>
                  {!isEdit && (
                    <div className="space-y-1.5">
                      <Label htmlFor="role-start-from">Start from</Label>
                      <Select
                        onValueChange={applyTemplate}
                        defaultValue="__blank__"
                      >
                        <SelectTrigger id="role-start-from">
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                          <SelectItem value="__blank__">
                            Blank (no permissions)
                          </SelectItem>
                          {systemRoles.map((r) => (
                            <SelectItem key={r.id} value={r.name}>
                              {r.name}
                            </SelectItem>
                          ))}
                        </SelectContent>
                      </Select>
                    </div>
                  )}
                </div>
                <div className="max-w-md space-y-1.5">
                  <Label htmlFor="role-desc">
                    Description{" "}
                    <span className="font-normal italic text-text-muted">
                      Optional
                    </span>
                  </Label>
                  <Input
                    id="role-desc"
                    value={description}
                    onChange={(e) => setDescription(e.target.value)}
                    placeholder="What this role is for"
                  />
                </div>

                {groups.map((group) => (
                  <fieldset
                    key={group.title}
                    className="rounded-[var(--radius)] border border-border p-4"
                  >
                    <legend className="flex items-center gap-2 px-1.5 text-xs font-semibold">
                      {group.title}
                      {group.enterprise && (
                        <span className="rounded-full bg-accent-soft px-2 py-0.5 text-[10px] font-bold text-accent">
                          Enterprise
                        </span>
                      )}
                    </legend>
                    <div className="grid gap-1 sm:grid-cols-2">
                      {group.items.map((p) => (
                        <label
                          key={p.key}
                          htmlFor={`perm-${p.key}`}
                          className="flex cursor-pointer items-start gap-2 rounded-[var(--radius)] px-1.5 py-1.5 text-xs hover:bg-surface-alt"
                        >
                          <input
                            id={`perm-${p.key}`}
                            type="checkbox"
                            className="mt-0.5 h-4 w-4 shrink-0 accent-accent"
                            checked={selected.has(p.key)}
                            onChange={() => togglePermission(p.key)}
                          />
                          <span>
                            <code className="block font-mono text-[12px] font-semibold">
                              {p.key}
                              {ENTERPRISE_KEYS.has(p.key) &&
                                !group.enterprise && (
                                  <span className="ml-1.5 rounded-full bg-accent-soft px-1.5 py-px align-middle text-[9px] font-bold text-accent">
                                    Ent
                                  </span>
                                )}
                            </code>
                            <span className="block text-text-muted">
                              {p.description}
                            </span>
                          </span>
                        </label>
                      ))}
                    </div>
                  </fieldset>
                ))}
              </div>

              <div className="h-fit space-y-3 rounded-[var(--radius)] border border-border bg-surface p-4 lg:sticky lg:top-0">
                <p className="text-sm font-semibold" aria-live="polite">
                  {selected.size} permission{selected.size === 1 ? "" : "s"}{" "}
                  selected{" "}
                  <span className="font-normal text-text-muted">
                    of {catalog.length}
                  </span>
                </p>
                <div className="flex gap-2">
                  <Button type="submit" disabled={saving}>
                    {saving ? "Saving…" : isEdit ? "Save role" : "Create role"}
                  </Button>
                  <Button
                    type="button"
                    variant="outline"
                    onClick={() => navigate({ to: "/access/rbac/roles" })}
                  >
                    Cancel
                  </Button>
                </div>
              </div>
            </div>
          </form>
        )}
      </EnterprisePanel>
    </div>
  );
}
