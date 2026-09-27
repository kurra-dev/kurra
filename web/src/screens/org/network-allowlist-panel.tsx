import { useState } from "react";
import { toast } from "sonner";

import { APIError } from "@/lib/api";
import {
  useNetworkAllowlist,
  useAddNetworkAllowlistEntry,
  useRemoveNetworkAllowlistEntry,
} from "@/lib/queries/network-allowlist";
import { EmptyState } from "@/components/empty-state";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Table,
  TableHeader,
  TableBody,
  TableRow,
  TableHead,
  TableCell,
} from "@/components/ui/table";

// NetworkAllowlistPanel is the UI for enterprise/netallowlist — an
// organization excepting specific private-network prefixes from
// internal/netguard's default SSRF block, so a self-hosted deployment
// can reach its own internal Artifactory/registry mirror without
// disabling SSRF protection entirely. See
// the private network allowlist design. Rendered only once the
// EnterprisePanel wrapping it (screens/org/index.tsx) has already
// unlocked, same "only mounts once licensed" pattern SSOPanel/
// OrgRBACPanel use — no separate enabled gating needed here.
export function NetworkAllowlistPanel({ orgID }: { orgID: string }) {
  const entries = useNetworkAllowlist(orgID);
  const addEntry = useAddNetworkAllowlistEntry(orgID);
  const removeEntry = useRemoveNetworkAllowlistEntry(orgID);
  const [prefix, setPrefix] = useState("");
  const [description, setDescription] = useState("");

  function handleAdd(e: React.FormEvent) {
    e.preventDefault();
    if (!prefix) return;
    addEntry.mutate(
      { prefix, description: description || undefined },
      {
        onSuccess: () => {
          setPrefix("");
          setDescription("");
        },
        onError: (err) =>
          toast.error(
            err instanceof APIError
              ? err.message
              : "Couldn't add allowlist entry.",
          ),
      },
    );
  }

  return (
    <div>
      {entries.isLoading && <Skeleton className="h-24 w-full" />}

      {entries.data && entries.data.length === 0 && (
        <EmptyState
          title="No private-network exceptions configured"
          description="Every request to a private or internal address is blocked by default — add an exception below for infrastructure this deployment should be able to reach."
        />
      )}

      {entries.data && entries.data.length > 0 && (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>Prefix</TableHead>
              <TableHead>Description</TableHead>
              <TableHead>Added by</TableHead>
              <TableHead className="text-right">
                <span className="sr-only">Actions</span>
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {entries.data.map((e) => (
              <TableRow key={e.id}>
                <TableCell className="font-mono text-xs">{e.prefix}</TableCell>
                <TableCell className="text-text-muted">
                  {e.description || "—"}
                </TableCell>
                <TableCell className="text-text-muted">{e.created_by}</TableCell>
                <TableCell className="text-right">
                  <Button
                    variant="outline"
                    size="sm"
                    disabled={removeEntry.isPending}
                    onClick={() =>
                      removeEntry.mutate(e.id, {
                        onError: (err) =>
                          toast.error(
                            err instanceof APIError
                              ? err.message
                              : "Couldn't remove entry.",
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

      <form onSubmit={handleAdd} className="mt-3 flex items-end gap-2">
        <div className="flex-1 space-y-1.5">
          <Label htmlFor="allowlist-prefix" className="text-xs text-text-muted">
            Prefix
          </Label>
          <Input
            id="allowlist-prefix"
            value={prefix}
            onChange={(e) => setPrefix(e.target.value)}
            placeholder="10.20.0.0/16 or artifactory.internal.corp"
          />
        </div>
        <div className="flex-1 space-y-1.5">
          <Label
            htmlFor="allowlist-description"
            className="text-xs text-text-muted"
          >
            Description (optional)
          </Label>
          <Input
            id="allowlist-description"
            value={description}
            onChange={(e) => setDescription(e.target.value)}
            placeholder="Internal Artifactory mirror"
          />
        </div>
        <Button type="submit" disabled={addEntry.isPending || !prefix}>
          Add
        </Button>
      </form>
    </div>
  );
}
