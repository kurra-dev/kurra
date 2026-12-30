import { useState } from "react";

import { Button } from "@/components/button";
import { CodeBlock } from "@/components/code-block";
import { InlineAlert } from "@/components/inline-alert";
import {
  Panel,
  PanelBody,
  PanelDescription,
  PanelHeader,
  PanelTitle,
} from "@/components/panel";

import { useApiErrorCopy } from "../../lib/api-error-copy";
import { useGCPSetup, type GCPDraft } from "../../lib/queries/storage";
import type { GCPBucketSetup, TenantBucket } from "../../lib/types-storage";
import { validateServiceAccount } from "./storage-model";
import { useStorageMessages } from "./storage.messages";

export interface StorageGCPSetupProps {
  tenantId: string;
  /** The saved configuration; null while the tenant has none. */
  bucket: TenantBucket | null;
  /** The bucket and service account in the form, trimmed. */
  draft: GCPDraft;
}

const keyOf = (d: GCPDraft) => `${d.bucket}\n${d.serviceAccount}`;

/**
 * The commands a Google Cloud Storage bucket needs: two grants and the claim object the server checks before it saves. For the
 * saved bucket they come with it; for anything else in the form they are got on request, and are not shown once the form changes.
 */
export function StorageGCPSetup({
  tenantId,
  bucket,
  draft,
}: StorageGCPSetupProps) {
  const t = useStorageMessages();
  const describe = useApiErrorCopy();
  const get = useGCPSetup(tenantId);
  const [askedFor, setAskedFor] = useState<string | null>(null);
  const current = askedFor === keyOf(draft);
  const savedSetup =
    bucket?.auth_mode === "gcp_service_account" &&
    bucket.bucket === draft.bucket &&
    bucket.service_account === draft.serviceAccount
      ? bucket.gcp_setup
      : undefined;
  const setup: GCPBucketSetup | undefined =
    savedSetup ?? (current ? get.data : undefined);
  const valid =
    draft.bucket !== "" && validateServiceAccount(draft.serviceAccount);

  return (
    <Panel aria-label={t.gcpSetupTitle} data-slot="storage-gcp-setup">
      <PanelHeader>
        <PanelTitle>{t.gcpSetupTitle}</PanelTitle>
        <PanelDescription>
          {savedSetup ? t.gcpSetupSavedDescription : t.gcpSetupDescription}
        </PanelDescription>
      </PanelHeader>
      <PanelBody className="grid gap-4">
        {setup ? (
          <CodeBlock
            label={t.gcpSetupCommandsLabel}
            code={setup.commands.join("\n")}
            language="shell"
            lineNumbers="off"
          />
        ) : (
          <>
            {current && get.isError ? (
              <InlineAlert tone="error" insertion="dynamic">
                {t.gcpSetupFailed(describe(get.error).reason)}
              </InlineAlert>
            ) : null}
            <div>
              <Button
                loading={current && get.isPending}
                onClick={() => {
                  setAskedFor(keyOf(draft));
                  get.mutate(draft);
                }}
                {...(valid
                  ? {}
                  : { unavailable: { reason: t.gcpSetupNeedsFields } })}
              >
                {t.gcpSetupGet}
              </Button>
            </div>
          </>
        )}
      </PanelBody>
    </Panel>
  );
}
