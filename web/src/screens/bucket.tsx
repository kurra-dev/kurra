import { useEffect, useState } from "react";
import { toast } from "sonner";

import { useAuth } from "@/lib/auth";
import {
  useBucket,
  usePutBucket,
  useDeleteBucket,
  useDefaultStorage,
  useTestBucketConnection,
} from "@/lib/queries/bucket";
import { APIError } from "@/lib/api";
import type { BucketAuthMode } from "@/lib/types";
import { PageHeader } from "@/components/page-header";
import { ConfirmDeleteDialog } from "@/components/confirm-delete-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Card, CardTitle } from "@/components/ui/card";
import {
  Select,
  SelectTrigger,
  SelectValue,
  SelectContent,
  SelectItem,
} from "@/components/ui/select";

// Two ways to authenticate to a tenant's bucket: "assume_role" (real AWS,
// cross-account STS, no long-lived secret kurra ever stores) or "static"
// (any S3-compatible endpoint — MinIO/RustFS/real AWS — with a
// long-lived access key kurra stores encrypted at rest), for an operator
// with no AWS account to assume a role from at all. See
// internal/bucket.AuthMode's doc.
// embedded skips the screen's own PageHeader — used when this is
// rendered as a section of screens/tenant-settings.tsx (which already
// has a CardTitle/CardDescription for it) rather than as its own
// standalone route.
export function BucketScreen({ embedded }: { embedded?: boolean } = {}) {
  const { me } = useAuth();
  const bucketQuery = useBucket(me.tenant.id);
  const putBucket = usePutBucket(me.tenant.id);
  const deleteBucket = useDeleteBucket(me.tenant.id);
  const testConnection = useTestBucketConnection(me.tenant.id);

  const notConfigured =
    bucketQuery.error instanceof APIError && bucketQuery.error.status === 404;
  const existing = bucketQuery.data;
  // Only fetched once it's actually needed — no point asking when a
  // tenant bucket is already configured and this fallback state won't
  // render at all.
  const defaultStorage = useDefaultStorage(notConfigured);

  const [authMode, setAuthMode] = useState<BucketAuthMode>(
    existing?.auth_mode ?? "assume_role",
  );
  // existing arrives asynchronously (after the query resolves), well
  // after authMode's own useState initializer already ran — this is what
  // actually picks up a previously-saved static-mode bucket's auth_mode
  // on load, not the initializer above (which only ever sees existing as
  // undefined on first render).
  useEffect(() => {
    if (existing) setAuthMode(existing.auth_mode);
  }, [existing]);
  const [bucket, setBucket] = useState("");
  const [region, setRegion] = useState("us-east-1");
  const [roleArn, setRoleArn] = useState("");
  const [endpoint, setEndpoint] = useState("");
  const [forcePathStyle, setForcePathStyle] = useState(false);
  const [accessKeyID, setAccessKeyID] = useState("");
  const [secretAccessKey, setSecretAccessKey] = useState("");
  const [error, setError] = useState<string | null>(null);

  function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    const b = bucket || existing?.bucket || "";
    const r = region || existing?.region || "";
    if (!b || !r) {
      setError("Bucket and region are required.");
      return;
    }

    if (authMode === "assume_role") {
      const arn = roleArn || existing?.role_arn || "";
      if (!arn.startsWith("arn:aws:iam::") || !arn.includes(":role/")) {
        setError(
          "A valid role_arn (arn:aws:iam::<account>:role/<name>) is required.",
        );
        return;
      }
      putBucket.mutate(
        { bucket: b, region: r, auth_mode: "assume_role", role_arn: arn },
        {
          onSuccess: () => toast.success("Bucket saved"),
          onError: (err) =>
            setError(
              err instanceof APIError ? err.message : "Couldn't save bucket.",
            ),
        },
      );
      return;
    }

    const keyID = accessKeyID || existing?.access_key_id || "";
    if (!keyID || !secretAccessKey) {
      setError("Access key ID and secret access key are required.");
      return;
    }
    putBucket.mutate(
      {
        bucket: b,
        region: r,
        auth_mode: "static",
        endpoint: endpoint || existing?.endpoint,
        force_path_style: forcePathStyle,
        access_key_id: keyID,
        secret_access_key: secretAccessKey,
      },
      {
        onSuccess: () => {
          toast.success("Bucket saved");
          setSecretAccessKey(""); // never re-shown or re-sent by default — see the field's own hint
        },
        onError: (err) =>
          setError(
            err instanceof APIError ? err.message : "Couldn't save bucket.",
          ),
      },
    );
  }

  return (
    <div>
      {!embedded && (
        <PageHeader
          level="panel"
          title="Bucket"
          subtitle="Bring your own S3-compatible bucket for this tenant's cached blobs — a real AWS account (via cross-account STS) or any self-hosted S3-compatible endpoint (MinIO, RustFS, ...)."
        />
      )}

      {bucketQuery.isLoading && <Skeleton className="h-52 w-full max-w-md" />}

      <div className="grid max-w-3xl gap-6 sm:grid-cols-2">
        <form onSubmit={handleSubmit} className="space-y-4" noValidate>
          {existing && (
            <Badge variant="success" className="w-fit">
              Configured
            </Badge>
          )}
          {error && (
            <Alert variant="destructive">
              <AlertDescription role="alert">{error}</AlertDescription>
            </Alert>
          )}

          <div className="space-y-1.5">
            <Label htmlFor="bucket-auth-mode">Auth mode</Label>
            <Select
              value={authMode}
              onValueChange={(v) => setAuthMode(v as BucketAuthMode)}
            >
              <SelectTrigger id="bucket-auth-mode">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="assume_role">IAM role (AWS)</SelectItem>
                <SelectItem value="static">Static credentials</SelectItem>
              </SelectContent>
            </Select>
          </div>

          <div className="space-y-1.5">
            <Label htmlFor="bucket-name">
              Bucket{" "}
              <span className="font-normal text-text-muted">Required</span>
            </Label>
            <Input
              id="bucket-name"
              defaultValue={existing?.bucket}
              onChange={(e) => setBucket(e.target.value)}
              placeholder="acme-kurra-cache"
            />
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="bucket-region">
              Region{" "}
              <span className="font-normal text-text-muted">Required</span>
            </Label>
            <Input
              id="bucket-region"
              defaultValue={existing?.region ?? region}
              onChange={(e) => setRegion(e.target.value)}
            />
          </div>

          {authMode === "assume_role" ? (
            <div className="space-y-1.5">
              <Label htmlFor="bucket-role-arn">
                IAM role ARN{" "}
                <span className="font-normal text-text-muted">Required</span>
              </Label>
              <Input
                id="bucket-role-arn"
                defaultValue={existing?.role_arn}
                onChange={(e) => setRoleArn(e.target.value)}
                placeholder="arn:aws:iam::123456789012:role/kurra-cache"
                aria-describedby="role-arn-hint"
              />
              <p id="role-arn-hint" className="text-xs text-text-muted">
                A role in your own AWS account, created ahead of time — the
                trust policy below is what it needs.
              </p>
            </div>
          ) : (
            <>
              <div className="space-y-1.5">
                <Label htmlFor="bucket-endpoint">
                  Endpoint{" "}
                  <span className="font-normal text-text-muted">
                    Blank for real AWS
                  </span>
                </Label>
                <Input
                  id="bucket-endpoint"
                  defaultValue={existing?.endpoint}
                  onChange={(e) => setEndpoint(e.target.value)}
                  placeholder="http://minio.internal:9000"
                />
              </div>
              <div className="flex items-center gap-2">
                <input
                  id="bucket-force-path-style"
                  type="checkbox"
                  defaultChecked={existing?.force_path_style}
                  onChange={(e) => setForcePathStyle(e.target.checked)}
                  className="h-4 w-4 rounded border-border-strong"
                />
                <Label htmlFor="bucket-force-path-style" className="font-normal">
                  Force path-style addressing (most self-hosted S3-compatible
                  backends need this)
                </Label>
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="bucket-access-key-id">
                  Access key ID{" "}
                  <span className="font-normal text-text-muted">Required</span>
                </Label>
                <Input
                  id="bucket-access-key-id"
                  defaultValue={existing?.access_key_id}
                  onChange={(e) => setAccessKeyID(e.target.value)}
                />
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="bucket-secret-access-key">
                  Secret access key{" "}
                  <span className="font-normal text-text-muted">
                    {existing ? "Leave blank to keep the current one" : "Required"}
                  </span>
                </Label>
                <Input
                  id="bucket-secret-access-key"
                  type="password"
                  value={secretAccessKey}
                  onChange={(e) => setSecretAccessKey(e.target.value)}
                  autoComplete="new-password"
                />
                <p className="text-xs text-text-muted">
                  Write-only — kurra never displays a saved secret back.
                </p>
              </div>
            </>
          )}

          <div className="flex gap-2.5 pt-1">
            <Button type="submit" disabled={putBucket.isPending}>
              {putBucket.isPending
                ? "Saving…"
                : existing
                  ? "Save"
                  : "Configure bucket"}
            </Button>
            {existing && (
              <Button
                type="button"
                variant="outline"
                disabled={testConnection.isPending}
                onClick={() =>
                  testConnection.mutate(undefined, {
                    onSuccess: (result) =>
                      result.ok
                        ? toast.success("Connection succeeded")
                        : toast.error(`Connection failed: ${result.reason}`),
                    onError: (err) =>
                      toast.error(`Couldn't test connection: ${(err as Error).message}`),
                  })
                }
              >
                {testConnection.isPending ? "Testing…" : "Test connection"}
              </Button>
            )}
            {existing && (
              <ConfirmDeleteDialog
                trigger={
                  <Button type="button" variant="destructive">
                    Remove bucket
                  </Button>
                }
                title="Remove bucket configuration"
                description={`This stops Kurra from writing to "${existing.bucket}" — cached objects already there are untouched, but this tenant falls back to the deployment's default store.`}
                confirmLabel="Remove"
                pending={deleteBucket.isPending}
                onConfirm={() =>
                  deleteBucket.mutate(undefined, {
                    onSuccess: () => toast.success("Bucket removed"),
                  })
                }
              />
            )}
          </div>
        </form>

        {existing?.auth_mode === "assume_role" && (
          <div className="space-y-4">
            <Card>
              <CardTitle>Trust policy</CardTitle>
              <p className="mb-2 text-xs text-text-muted">
                Paste as your role&apos;s trust policy.
              </p>
              <pre className="max-h-40 overflow-auto rounded-[var(--radius)] bg-surface-alt p-3 font-mono text-xs">
                {existing.trust_policy}
              </pre>
            </Card>
            <Card>
              <CardTitle>Bucket policy</CardTitle>
              <p className="mb-2 text-xs text-text-muted">
                Paste as your bucket&apos;s own policy.
              </p>
              <pre className="max-h-40 overflow-auto rounded-[var(--radius)] bg-surface-alt p-3 font-mono text-xs">
                {existing.bucket_policy}
              </pre>
            </Card>
          </div>
        )}
      </div>

      {notConfigured && !bucketQuery.isLoading && (
        <div className="mt-4 max-w-md">
          <p className="mb-3 text-sm text-text-muted">
            No bucket configured yet — this tenant is using the
            deployment&apos;s default blob store:
          </p>
          {defaultStorage.isLoading && <Skeleton className="h-24 w-full" />}
          {defaultStorage.data && (
            <Card>
              <dl className="grid grid-cols-2 gap-3 text-sm">
                <div>
                  <dt className="text-text-muted">Kind</dt>
                  <dd className="font-mono">S3-compatible</dd>
                </div>
                <div>
                  <dt className="text-text-muted">Bucket</dt>
                  <dd className="font-mono">{defaultStorage.data.bucket}</dd>
                </div>
                <div className="col-span-2">
                  <dt className="text-text-muted">Endpoint</dt>
                  <dd className="break-all font-mono text-xs">
                    {defaultStorage.data.endpoint ||
                      "Amazon S3 (no custom endpoint)"}
                  </dd>
                </div>
                <div>
                  <dt className="text-text-muted">Region</dt>
                  <dd className="font-mono">{defaultStorage.data.region}</dd>
                </div>
              </dl>
            </Card>
          )}
        </div>
      )}
    </div>
  );
}
