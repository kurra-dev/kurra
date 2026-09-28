import { useState } from "react";

import { useInfiniteMyActivity } from "@/lib/queries/account";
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

// AccountActivity is /account/activity — the "Activity" tab of
// AccountLayout (account-layout.tsx). See AccountLayout's doc for why
// this is a real route now instead of a client-side tab.
export function AccountActivity() {
  const [action, setAction] = useState<string>("all");
  const [fromDate, setFromDate] = useState("");
  const [toDate, setToDate] = useState("");

  const activity = useInfiniteMyActivity({
    action: action === "all" ? undefined : action,
    from: dateInputToRFC3339(fromDate, "start"),
    to: dateInputToRFC3339(toDate, "end"),
  });

  const rows = activity.data?.pages.flatMap((p) => p.data) ?? [];
  const availableActions = activity.data?.pages[0]?.meta.available_actions ?? [];
  const hasFilters = action !== "all" || fromDate !== "" || toDate !== "";

  return (
    <Card>
      <div className="mb-4">
        <CardTitle>Recent Activity</CardTitle>
        <CardDescription>
          Actions recorded against your identity, across every tenant of
          your organization where your account has access. Newest first.
        </CardDescription>
      </div>

      <div className="mb-4 flex flex-wrap items-end gap-3">
        <div className="space-y-1.5">
          <Label htmlFor="activity-action">Action</Label>
          <Select value={action} onValueChange={setAction}>
            <SelectTrigger id="activity-action" className="w-[220px]">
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
          <Label htmlFor="activity-from">From</Label>
          <Input
            id="activity-from"
            type="date"
            className="w-[160px]"
            value={fromDate}
            onChange={(e) => setFromDate(e.target.value)}
          />
        </div>
        <div className="space-y-1.5">
          <Label htmlFor="activity-to">To</Label>
          <Input
            id="activity-to"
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
              setAction("all");
              setFromDate("");
              setToDate("");
            }}
          >
            Clear filters
          </Button>
        )}
      </div>

      {activity.isLoading && <Skeleton className="h-24 w-full" />}

      {activity.data && rows.length === 0 && (
        <p className="py-4 text-center text-sm text-text-muted">
          {hasFilters
            ? "No activity matches these filters."
            : "No recorded activity yet."}
        </p>
      )}

      {rows.length > 0 && (
        <>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Action</TableHead>
                <TableHead>Details</TableHead>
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
                    {[event.artifact, event.detail].filter(Boolean).join(" — ") ||
                      "–"}
                  </TableCell>
                  <TableCell className="text-text-muted">
                    {event.tenant_name || "–"}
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
