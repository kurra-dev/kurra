import { useMemo } from "react";

import { FirstRunEmpty } from "@/components/first-run-empty";
import { InlineAlert } from "@/components/inline-alert";

import { APIError } from "../../lib/api";
import {
  useBucket,
  useHasCachedArtifacts,
  useTokens,
} from "../../lib/queries/packages";
import { useRegistries } from "../../lib/queries/registries";
import { buildClients } from "./clients";
import { coldStartLinks } from "./links";
import { useColdStartMessages } from "./package-browser.messages";

const go = (href: string) => () => window.location.assign(href);

/**
 * The cold-start checklist (first-run-empty) shown while nothing is searched or picked and nothing is cached,
 * driven by the real mirrors, tokens, bucket and cached-artifacts queries. (With cached packages the page
 * shows the centered search, pills and prompt instead; see package-browser.tsx.)
 */
export function UnselectedPane({
  tenantID,
  tenantName,
  permissions,
}: {
  tenantID: string;
  tenantName: string;
  permissions: readonly string[];
}) {
  const coldStartMessages = useColdStartMessages();
  const can = (permission: string) => permissions.includes(permission);
  const cached = useHasCachedArtifacts(tenantID);
  // Every tenant starts with default mirrors of the public registries, so this step is usually done already.
  const mirrors = useRegistries(
    tenantID,
    "mirror",
    ["active"],
    can("registries:read"),
  );
  const tokens = useTokens(tenantID, can("tokens:read"));
  const bucket = useBucket(tenantID, can("bucket:read"));
  const endpoint = window.location.origin;
  const clients = useMemo(() => buildClients(endpoint), [endpoint]);

  const loading =
    cached.isLoading ||
    mirrors.isPending ||
    (can("tokens:read") && tokens.isLoading) ||
    (can("bucket:read") && bucket.isLoading);
  const failed =
    cached.isError ||
    (mirrors.failed.length > 0 && !mirrors.forbidden) ||
    tokens.isError;
  const noBucket =
    bucket.error instanceof APIError && bucket.error.status === 404;

  const status = failed
    ? ({
        status: "error",
        error: {
          message: coldStartMessages.loadError,
          onRetry: () => {
            void cached.refetch();
            mirrors.refetch();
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
          // The tenant's page is under Organization, which needs an organization role.
          {...(can("org_tenants:read")
            ? {
                action: {
                  label: coldStartMessages.bucketAction,
                  onClick: go(coldStartLinks.tenant(tenantID)),
                },
              }
            : {})}
        >
          {coldStartMessages.bucketBody}
          {can("org_tenants:read") ? null : (
            <> {coldStartMessages.bucketAskOwner}</>
          )}
        </InlineAlert>
      )}
      <FirstRunEmpty
        {...status}
        progress={{
          upstreams: mirrors.rows.length,
          tokens: tokens.data?.length ?? 0,
          cachedRequests: 0,
        }}
        denied={{
          ...(can("registries:admin")
            ? {}
            : { "add-upstream": { requires: "registries:admin" } }),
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
