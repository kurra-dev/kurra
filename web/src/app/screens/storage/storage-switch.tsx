import { useState } from "react";

import { Button } from "@/components/button";
import { InlineAlert } from "@/components/inline-alert";
import {
  Panel,
  PanelBody,
  PanelDescription,
  PanelHeader,
  PanelTitle,
} from "@/components/panel";

import { APIError } from "../../lib/api";
import { useApiErrorCopy } from "../../lib/api-error-copy";
import { useAssumeRolePolicies } from "../../lib/queries/storage";
import type { TenantBucket } from "../../lib/types-storage";
import { StoragePolicies } from "./storage-policies";
import { validateRoleArn } from "./storage-model";
import { useStorageMessages } from "./storage.messages";

export interface StorageSwitchPoliciesProps {
  tenantId: string;
  /** The saved bucket, still static. */
  bucket: TenantBucket;
  /** The role ARN in the form, trimmed. */
  roleArn: string;
}

/**
 * Switching a bucket that holds content from an access key to a role: the server assumes the role to check the bucket before it
 * saves, so the role's policies have to be in AWS first. This gets them for the role in the form, on request. Policies got for
 * another ARN than the one now in the form are not shown.
 */
export function StorageSwitchPolicies({
  tenantId,
  bucket,
  roleArn,
}: StorageSwitchPoliciesProps) {
  const t = useStorageMessages();
  const describe = useApiErrorCopy();
  const get = useAssumeRolePolicies(tenantId);
  const [askedFor, setAskedFor] = useState<string | null>(null);
  const current = askedFor === roleArn;
  const valid = validateRoleArn(roleArn);

  if (current && get.data)
    return (
      <StoragePolicies
        bucket={{
          ...bucket,
          trust_policy: get.data.trust_policy,
          bucket_policy: get.data.bucket_policy,
        }}
        description={t.switchPoliciesDescription}
      />
    );

  return (
    <Panel aria-label={t.switchTitle} data-slot="storage-switch">
      <PanelHeader>
        <PanelTitle>{t.switchTitle}</PanelTitle>
        <PanelDescription>{t.switchDescription}</PanelDescription>
      </PanelHeader>
      <PanelBody className="grid gap-4">
        {current && get.isError ? (
          <InlineAlert tone="error" insertion="dynamic">
            {/* A 409 is the server's sentence: the bucket has no external ID yet. */}
            {t.switchFailed(
              get.error instanceof APIError && get.error.status === 409
                ? get.error.message
                : describe(get.error).reason,
            )}
          </InlineAlert>
        ) : null}
        <div>
          <Button
            loading={current && get.isPending}
            onClick={() => {
              setAskedFor(roleArn);
              get.mutate(roleArn);
            }}
            {...(valid ? {} : { unavailable: { reason: t.switchNeedsRole } })}
          >
            {t.switchGet}
          </Button>
        </div>
      </PanelBody>
    </Panel>
  );
}
