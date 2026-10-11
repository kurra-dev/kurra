import { useMemo } from "react";

import { FirstRunEmpty } from "@/components/first-run-empty";

import { useHasCachedArtifacts, useTokens } from "../../lib/queries/packages";
import { useRegistries } from "../../lib/queries/registries";
import { storageStateOf, useTenantBucket } from "../../lib/queries/storage";
import { StorageBanner } from "../registry-common/storage-banner";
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
  const bucket = useTenantBucket(tenantID, can("bucket:read"));
  const tokensHref = coldStartLinks.tokens;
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
  const noBucket = storageStateOf(bucket) === "none";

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
        <StorageBanner
          canWrite={can("bucket:write")}
          href={coldStartLinks.storage}
        />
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
            onSelect: tokensHref ? go(tokensHref) : () => undefined,
            doneHref: tokensHref ?? "",
          },
        }}
        unavailable={
          tokensHref
            ? undefined
            : {
                "create-token": { reason: coldStartMessages.tokensUnavailable },
              }
        }
      />
    </div>
  );
}
