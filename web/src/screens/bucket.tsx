import { useState } from "react";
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
import { PageHeader } from "@/components/page-header";
import { ConfirmDeleteDialog } from "@/components/confirm-delete-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Card, CardTitle } from "@/components/ui/card";

// RegistryBucket.dc.html draws a "Connected" badge, a raw endpoint/
// access-key/secret-key form, and a "Test connection" button — none of
// which match the real design: kurra's bucket model is cross-account
// STS AssumeRole (internal/bucket's own doc — deliberately AWS-only, no
// generic S3-compatible endpoint, no long-lived secret kurra ever
// stores), so this uses the real bucket/region/role_arn fields instead,
// a "Configured" badge (real: a row exists) rather than a fabricated
// live "Connected" claim, and a real "Test connection" backed by
// bucketTestConnectionHandler's own AssumeRole + S3 round trip.
export function BucketScreen() {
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

  const [bucket, setBucket] = useState("");
  const [region, setRegion] = useState("us-east-1");
  const [roleArn, setRoleArn] = useState("");
  const [error, setError] = useState<string | null>(null);

  function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    const b = bucket || existing?.bucket || "";
    const r = region || existing?.region || "";
    const arn = roleArn || existing?.role_arn || "";
    if (
      !b ||
      !r ||
      !arn.startsWith("arn:aws:iam::") ||
      !arn.includes(":role/")
    ) {
      setError(
        "Bucket, region, and a valid role_arn (arn:aws:iam::<account>:role/<name>) are all required.",
      );
      return;
    }
    putBucket.mutate(
      { bucket: b, region: r, role_arn: arn },
      {
        onSuccess: () => toast.success("Bucket saved"),
        onError: (err) =>
          setError(
            err instanceof APIError ? err.message : "Couldn't save bucket.",
          ),
      },
    );
  }

  return (
    <div>
      <PageHeader
        level="panel"
        title="Bucket"
        subtitle="Bring your own S3 bucket for this tenant's cached blobs, via cross-account STS AssumeRole."
      />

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
              A role in your own AWS account, created ahead of time — the trust
              policy below is what it needs.
            </p>
          </div>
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

        {existing && (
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
