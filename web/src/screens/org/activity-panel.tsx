import { useState } from "react";
import { toast } from "sonner";
import { Download } from "lucide-react";

import { useAuth } from "@/lib/auth";
import { api, APIError } from "@/lib/api";
import { useInfiniteOrgActivity } from "@/lib/queries/org-activity";
import { useOrgTenants, useOrgMembers } from "@/lib/queries/org-tenants";
import { useEntitlements } from "@/lib/queries/org";
import { formatAuditAction, dateInputToRFC3339 } from "@/lib/audit-format";
import { RelativeTime } from "@/components/local-time";
import { Card, CardTitle, CardDescription } from "@/components/ui/card";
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
import {
  Table,
  TableHeader,
  TableBody,
  TableRow,
  TableHead,
  TableCell,
} from "@/components/ui/table";

// OrgActivity is /organization/activity — the Organization settings
// group's "Activity" tab (see OrganizationLayout), the org-wide
// counterpart to the personal Account Activity tab
// (screens/account-activity.tsx): aggregating every tenant-scoped event
// across every tenant of the organization plus the organization's own
// events, with added Tenant/User filters. Unlike the export button
// below, browsing this feed is OSS-core (audit:read + OrgRoleOwner,
// never entitlement-gated) — see entitlement.FeatureAuditExport's own
// doc for why only bulk export/download is a licensed capability.
export function OrgActivity() {
  const { me } = useAuth();
  const orgID = me.organization.id;

  const [tenantID, setTenantID] = useState<string>("all");
  const [actor, setActor] = useState<string>("all");
  const [action, setAction] = useState<string>("all");
  const [fromDate, setFromDate] = useState("");
  const [toDate, setToDate] = useState("");
  const [format, setFormat] = useState<"ndjson" | "csv">("ndjson");
  const [exporting, setExporting] = useState(false);

  const tenants = useOrgTenants(orgID);
  const members = useOrgMembers(orgID);
  const entitlements = useEntitlements(orgID);

  const filters = {
    tenant_id: tenantID === "all" ? undefined : tenantID,
    actor: actor === "all" ? undefined : actor,
    action: action === "all" ? undefined : action,
    from: dateInputToRFC3339(fromDate, "start"),
    to: dateInputToRFC3339(toDate, "end"),
  };
  const activity = useInfiniteOrgActivity(orgID, filters);

  const rows = activity.data?.pages.flatMap((p) => p.data) ?? [];
  const availableActions = activity.data?.pages[0]?.meta.available_actions ?? [];
  const hasFilters =
    tenantID !== "all" || actor !== "all" || action !== "all" || fromDate !== "" || toDate !== "";

  const tenantNames = new Map((tenants.data ?? []).map((t) => [t.id, t.name]));
  // actor (a tenant-scoped tenancy.User.ID) -> email, for the table's own
  // User column — the row already has its own Tenant column, so the
  // actor's email alone is the useful label here.
  const actorEmails = new Map(
    (members.data ?? []).flatMap((m) => m.tenants.map((t) => [t.user_id, m.email] as const)),
  );
  // One Select option per distinct email — the filter dropdown shows
  // only the user, not which tenant account it resolves to (the Tenant
  // filter next to it already covers that dimension). A person with
  // accounts in more than one tenant still filters by exactly one
  // underlying tenancy.User.ID (audit.Event.Actor's own shape), so this
  // picks their first tenant account; switching the Tenant filter to
  // one of their other tenants and re-picking the User filter reaches
  // the rest.
  const seenEmails = new Set<string>();
  const userCandidates = (members.data ?? []).flatMap((m) => {
    const first = m.tenants[0];
    if (seenEmails.has(m.email) || !first) return [];
    seenEmails.add(m.email);
    return [{ userID: first.user_id, label: m.email }];
  });

  const forbidden = activity.error instanceof APIError && activity.error.status === 403;

  async function handleExport() {
    setExporting(true);
    try {
      const url = api.organizations.activityExportURL(orgID, { ...filters, format });
      const res = await fetch(url, { credentials: "include" });
      if (!res.ok) {
        let message = res.statusText;
        try {
          const body = await res.json();
          message = body?.error?.message ?? message;
        } catch {
          // Non-JSON error body — fall back to statusText above.
        }
        toast.error(message || "Couldn't export activity.");
        return;
      }
      const blob = await res.blob();
      const disposition = res.headers.get("content-disposition") ?? "";
      const match = /filename="([^"]+)"/.exec(disposition);
      const filename = match?.[1] ?? `audit-events-org-activity-${orgID}.${format}`;
      const objectURL = URL.createObjectURL(blob);
      const a = document.createElement("a");
      a.href = objectURL;
      a.download = filename;
      document.body.appendChild(a);
      a.click();
      a.remove();
      URL.revokeObjectURL(objectURL);
    } catch {
      toast.error("Couldn't export activity.");
    } finally {
      setExporting(false);
    }
  }

  return (
    <Card>
      <div className="mb-4 flex flex-wrap items-start justify-between gap-3">
        <div>
          <CardTitle>Organization Activity</CardTitle>
          <CardDescription>
            Every action recorded across every tenant of this organization, plus
            organization-level changes. Newest first.
          </CardDescription>
        </div>
        <div className="flex items-end gap-2">
          <div className="space-y-1.5">
            <Label htmlFor="activity-format">Format</Label>
            <Select value={format} onValueChange={(v) => setFormat(v as "ndjson" | "csv")}>
              <SelectTrigger id="activity-format" size="sm" className="w-[110px]" disabled={!entitlements.data?.audit_export}>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="ndjson">NDJSON</SelectItem>
                <SelectItem value="csv">CSV</SelectItem>
              </SelectContent>
            </Select>
          </div>
          {entitlements.data?.audit_export ? (
            <Button variant="outline" size="sm" onClick={handleExport} disabled={exporting}>
              <Download className="mr-1.5 h-3.5 w-3.5" aria-hidden="true" />
              {exporting ? "Exporting…" : "Export"}
            </Button>
          ) : (
            <a
              href={`mailto:sales@kurra.dev?subject=${encodeURIComponent("Upgrading to unlock audit export")}`}
              className="text-sm font-medium text-accent hover:underline"
              title="Bulk CSV/NDJSON export is an enterprise feature — contact sales to unlock it."
            >
              Upgrade to export →
            </a>
          )}
        </div>
      </div>

      <div className="mb-4 flex flex-wrap items-end gap-3">
        <div className="space-y-1.5">
          <Label htmlFor="org-activity-tenant">Tenant</Label>
          <Select value={tenantID} onValueChange={setTenantID}>
            <SelectTrigger id="org-activity-tenant" className="w-[200px]">
              <SelectValue placeholder={tenants.isLoading ? "Loading tenants…" : undefined} />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="all">All tenants</SelectItem>
              {(tenants.data ?? []).map((t) => (
                <SelectItem key={t.id} value={t.id}>
                  {t.name}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
        <div className="space-y-1.5">
          <Label htmlFor="org-activity-user">User</Label>
          <Select value={actor} onValueChange={setActor}>
            <SelectTrigger id="org-activity-user" className="w-[220px]">
              <SelectValue placeholder={members.isLoading ? "Loading users…" : undefined} />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="all">All users</SelectItem>
              {userCandidates.map((u) => (
                <SelectItem key={u.userID} value={u.userID}>
                  {u.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
        <div className="space-y-1.5">
          <Label htmlFor="org-activity-action">Action</Label>
          <Select value={action} onValueChange={setAction}>
            <SelectTrigger id="org-activity-action" className="w-[220px]">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="all">All actions</SelectItem>
              {availableActions.map((a) => (
                <SelectItem key={a} value={a}>
                  {formatAuditAction(a)}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
        <div className="space-y-1.5">
          <Label htmlFor="org-activity-from">From</Label>
          <Input
            id="org-activity-from"
            type="date"
            className="w-[160px]"
            value={fromDate}
            onChange={(e) => setFromDate(e.target.value)}
          />
        </div>
        <div className="space-y-1.5">
          <Label htmlFor="org-activity-to">To</Label>
          <Input
            id="org-activity-to"
            type="date"
            className="w-[160px]"
            value={toDate}
            onChange={(e) => setToDate(e.target.value)}
          />
        </div>
        {hasFilters && (
          <Button
            variant="outline"
            size="sm"
            onClick={() => {
              setTenantID("all");
              setActor("all");
              setAction("all");
              setFromDate("");
              setToDate("");
            }}
          >
            Clear filters
          </Button>
        )}
      </div>

      {forbidden && (
        <p className="py-4 text-center text-sm text-text-muted">
          You need to be an organization owner to view this.
        </p>
      )}

      {!forbidden && activity.isLoading && <Skeleton className="h-24 w-full" />}

      {!forbidden && activity.data && rows.length === 0 && (
        <p className="py-4 text-center text-sm text-text-muted">
          {hasFilters ? "No activity matches these filters." : "No recorded activity yet."}
        </p>
      )}

      {!forbidden && rows.length > 0 && (
        <>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Action</TableHead>
                <TableHead>Details</TableHead>
                <TableHead>User</TableHead>
                <TableHead>Tenant</TableHead>
                <TableHead>When</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {rows.map((event, i) => (
                <TableRow key={`${event.created_at}-${i}`}>
                  <TableCell className="font-semibold">
                    {formatAuditAction(event.action)}
                  </TableCell>
                  <TableCell className="text-text-muted">
                    {[event.artifact, event.detail].filter(Boolean).join(" — ") || "–"}
                  </TableCell>
                  <TableCell className="text-text-muted">
                    {actorEmails.get(event.actor) || event.actor || "–"}
                  </TableCell>
                  <TableCell className="text-text-muted">
                    {(event.tenant_id && tenantNames.get(event.tenant_id)) || "–"}
                  </TableCell>
                  <TableCell className="text-text-muted">
                    <RelativeTime iso={event.created_at} />
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
          {activity.hasNextPage && (
            <div className="mt-4 flex justify-center">
              <Button
                variant="outline"
                size="sm"
                onClick={() => activity.fetchNextPage()}
                disabled={activity.isFetchingNextPage}
              >
                {activity.isFetchingNextPage ? "Loading…" : "Load more"}
              </Button>
            </div>
          )}
        </>
      )}
    </Card>
  );
}
