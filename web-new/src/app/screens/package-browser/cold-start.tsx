import { useMemo } from "react";

import { FirstRunEmpty } from "@/components/first-run-empty";
import { InlineAlert } from "@/components/inline-alert";
import { Skeleton } from "@/components/skeleton";

import { APIError } from "../../lib/api";
import {
  useBucket,
  useCredentials,
  useHasCachedArtifacts,
  useTokens,
} from "../../lib/queries/packages";
import { buildClients } from "./clients";
import { coldStartLinks } from "./links";
import {
  coldStartMessages,
  packageBrowserMessages,
} from "./package-browser.messages";
import type { ReactNode } from "react";

const go = (href: string) => () => window.location.assign(href);

/**
 * The right-hand content while nothing is searched or picked: the quiet prompt when the tenant has cached
 * packages, else the cold-start checklist (first-run-empty) driven by the real credentials, tokens, bucket and
 * cached-artifacts queries. `pills` render under the prompt only (browsing by ecosystem is noise during setup).
 */
export function UnselectedPane({
  tenantID,
  tenantName,
  permissions,
  pills,
}: {
  tenantID: string;
  tenantName: string;
  permissions: readonly string[];
  pills: ReactNode;
}) {
  const can = (permission: string) => permissions.includes(permission);
  const cached = useHasCachedArtifacts(tenantID);
  const credentials = useCredentials(tenantID, can("credentials:read"));
  const tokens = useTokens(tenantID, can("tokens:read"));
  const bucket = useBucket(tenantID, can("bucket:read"));
  const endpoint = window.location.origin;
  const clients = useMemo(() => buildClients(endpoint), [endpoint]);

  if (cached.isLoading) {
    return <Skeleton variant="block" className="h-64 w-full" />;
  }
  if (cached.data) {
    return (
      <div
        data-slot="package-browser-prompt"
        className="mx-auto flex w-full max-w-form flex-col items-center gap-4"
      >
        <p className="text-center text-body text-fg-muted">
          {packageBrowserMessages.prompt} {packageBrowserMessages.tenantHint}
        </p>
        {pills}
      </div>
    );
  }

  const loading =
    (can("credentials:read") && credentials.isLoading) ||
    (can("tokens:read") && tokens.isLoading) ||
    (can("bucket:read") && bucket.isLoading);
  const failed = cached.isError || credentials.isError || tokens.isError;
  const noBucket =
    bucket.error instanceof APIError && bucket.error.status === 404;

  const status = failed
    ? ({
        status: "error",
        error: {
          message: coldStartMessages.loadError,
          onRetry: () => {
            void cached.refetch();
            void credentials.refetch();
            void tokens.refetch();
          },
        },
      } as const)
    : ({ status: loading ? "loading" : "ready" } as const);

  return (
    <div
      data-slot="package-browser-cold-start"
      className="mx-auto flex w-full max-w-[var(--x-first-run-panel-w,760px)] flex-col gap-4"
    >
      {noBucket && (
        <InlineAlert
          tone="warning"
          title={coldStartMessages.bucketTitle}
          action={{
            label: coldStartMessages.bucketAction,
            onClick: go(coldStartLinks.tenant(tenantID)),
          }}
        >
          {coldStartMessages.bucketBody}
        </InlineAlert>
      )}
      <FirstRunEmpty
        {...status}
        progress={{
          upstreams: credentials.data?.length ?? 0,
          tokens: tokens.data?.length ?? 0,
          cachedRequests: 0,
        }}
        denied={{
          ...(can("upstreams:write")
            ? {}
            : { "add-upstream": { requires: "upstreams:write" } }),
          ...(can("tokens:write")
            ? {}
            : { "create-token": { requires: "tokens:write" } }),
        }}
        clients={clients}
        scope={tenantName}
        endpoint={endpoint}
        actions={{
          addUpstream: {
            onSelect: go(coldStartLinks.upstreams),
            doneHref: coldStartLinks.upstreams,
          },
          createToken: {
            onSelect: go(coldStartLinks.tokens),
            doneHref: coldStartLinks.tokens,
          },
        }}
      />
    </div>
  );
}
