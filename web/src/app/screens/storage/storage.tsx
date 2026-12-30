import { useState, type ReactNode } from "react";
import { Trans } from "@lingui/react/macro";

import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
import { ConfirmDialog, ConfirmName } from "@/components/confirm-dialog";
import type { NavigationBlocker } from "@/components/create-edit-form";
import { resolveZone } from "@/components/datetime-picker";
import { EmptyState } from "@/components/empty-state";
import { InlineAlert } from "@/components/inline-alert";
import { Spinner } from "@/components/loading-indicator";
import {
  PageHeader,
  PageHeaderDescription,
  PageHeaderTitle,
} from "@/components/page-header";
import {
  Panel,
  PanelBody,
  PanelDescription,
  PanelHeader,
  PanelTitle,
} from "@/components/panel";
import { StickyScope } from "@/components/sticky-regions";
import { useToast } from "@/components/toast";

import { useApiErrorCopy } from "../../lib/api-error-copy";
import { useTenantMe } from "../../lib/auth";
import {
  storageStateOf,
  useRemoveBucket,
  useTenantBucket,
  type GCPDraft,
} from "../../lib/queries/storage";
import { TenantName } from "../../lib/tenant-name";
import { useDocumentTitle } from "../../lib/use-document-title";
import { useTimeZonePreference } from "../../lib/use-time-zone";
import { StoragePolicies } from "./storage-policies";
import { StorageForm } from "./storage-form";
import { StorageGCPSetup } from "./storage-gcp";
import { StorageSwitchPolicies } from "./storage-switch";
import { StorageTest } from "./storage-test";
import { STORAGE_ROUTE_KEY, useStorageMessages } from "./storage.messages";

export interface ObjectStorageProps {
  /** The router's blocker for the form's unsaved-changes guard. */
  navigationBlocker?: NavigationBlocker;
}

/**
 * Registry > Object storage: the tenant's bucket (S3-compatible or Google Cloud Storage). Reading needs bucket:read, changing and removing
 * bucket:write, the connection test bucket:test. Nothing can be fetched or published until it is saved. See ./README.md.
 */
export function ObjectStorage({ navigationBlocker }: ObjectStorageProps) {
  const t = useStorageMessages();
  const describe = useApiErrorCopy();
  const me = useTenantMe();
  const toast = useToast();
  const has = (p: string) => me.permissions.includes(p);
  const canRead = has("bucket:read");
  const canWrite = has("bucket:write");
  const canTest = has("bucket:test");
  const tenantId = me.tenant.id;
  const tenantName = me.tenant.name;
  const [zone] = useTimeZonePreference();
  const iana = resolveZone(zone);
  const bucket = useTenantBucket(tenantId, canRead);
  const remove = useRemoveBucket(tenantId);
  const state = storageStateOf(bucket);
  const saved = bucket.data ?? null;
  const name = saved?.bucket ?? "";
  const [removing, setRemoving] = useState(false);
  const [removeError, setRemoveError] = useState<ReactNode>(null);
  // The role ARN in the form while a static bucket with content is being switched to a role.
  const [switchRole, setSwitchRole] = useState<string | null>(null);
  // The bucket and service account in the form while a Google service account is chosen.
  const [gcpDraft, setGCPDraft] = useState<GCPDraft | null>(null);

  // Before the header's own effect checks the title (PGH-05).
  useDocumentTitle(t.documentTitle);

  let body: ReactNode;
  if (!canRead) {
    body = (
      <EmptyState
        variant="no-permission"
        level={2}
        title={t.noPermissionTitle}
        description={t.noPermissionDescription}
      />
    );
  } else if (bucket.isPending) {
    body = (
      <div className="flex min-h-40 items-center justify-center">
        <Spinner label={t.loading} />
      </div>
    );
  } else if (state === "unknown") {
    body = (
      <InlineAlert tone="error" insertion="dynamic">
        <span>{t.loadError}</span> <span>{describe(bucket.error).reason}</span>{" "}
        <Button onClick={() => void bucket.refetch()}>{t.retry}</Button>
      </InlineAlert>
    );
  } else {
    body = (
      <StickyScope>
        <div className="grid min-w-0 gap-6">
          {saved ? (
            <InlineAlert
              tone={saved.can_presign ? "info" : "warning"}
              insertion="static"
            >
              {saved.can_presign ? t.canPresign : t.cannotPresign}
            </InlineAlert>
          ) : (
            <InlineAlert tone="warning" insertion="static" title={t.noneTitle}>
              {canWrite ? t.noneBodyWrite : t.noneBodyReadOnly}
            </InlineAlert>
          )}

          {/* The form on the left; testing and removing the saved configuration beside it once the panel is wide
              enough, below it otherwise (removing last). */}
          <div className="grid min-w-0 items-start gap-6 @cq-lg/vp:grid-cols-[minmax(0,var(--form-max))_minmax(0,1fr)] @cq-lg/vp:gap-x-8">
            <div className="grid min-w-0 gap-6">
              <StorageForm
                bucket={saved}
                tenantId={tenantId}
                tenantName={me.tenant.name}
                canWrite={canWrite}
                navigationBlocker={navigationBlocker}
                onSaved={() => undefined}
                onRoleSwitch={setSwitchRole}
                onGCPDraft={setGCPDraft}
              />

              {gcpDraft ? (
                <StorageGCPSetup
                  tenantId={tenantId}
                  bucket={saved}
                  draft={gcpDraft}
                />
              ) : saved?.auth_mode === "assume_role" ? (
                <StoragePolicies bucket={saved} />
              ) : saved && switchRole !== null ? (
                <StorageSwitchPolicies
                  tenantId={tenantId}
                  bucket={saved}
                  roleArn={switchRole}
                />
              ) : null}
            </div>

            {saved ? (
              <div className="grid min-w-0 gap-6">
                <StorageTest
                  tenantId={tenantId}
                  canTest={canTest}
                  zone={iana}
                />

                {canWrite ? (
                  <Panel aria-label={t.removeTitle} data-slot="storage-remove">
                    <PanelHeader>
                      <PanelTitle>{t.removeTitle}</PanelTitle>
                      <PanelDescription>
                        {saved.has_content
                          ? t.removeBlocked
                          : t.removeDescription}
                      </PanelDescription>
                    </PanelHeader>
                    <PanelBody>
                      <Button
                        variant="danger"
                        aria-haspopup="dialog"
                        onClick={() => {
                          setRemoveError(null);
                          setRemoving(true);
                        }}
                        {...(saved.has_content
                          ? { unavailable: { reason: t.removeBlocked } }
                          : {})}
                      >
                        {t.removeAction}
                      </Button>
                    </PanelBody>
                  </Panel>
                ) : null}
              </div>
            ) : null}
          </div>
        </div>
      </StickyScope>
    );
  }

  return (
    <div data-slot="object-storage" className="flex min-w-0 flex-col gap-4">
      <PageHeader variant="object" routeKey={STORAGE_ROUTE_KEY}>
        <PageHeaderTitle>{t.pageTitle}</PageHeaderTitle>
        <PageHeaderDescription>
          <Trans
            id="object-storage.description"
            comment="Description under the Object storage heading. The placeholder is the tenant name, shown emphasized."
          >
            The bucket where Kurra keeps the packages it caches and the packages
            that the <TenantName>{tenantName}</TenantName> tenant publishes.
          </Trans>
        </PageHeaderDescription>
      </PageHeader>
      {body}

      {removing && saved ? (
        <ConfirmDialog
          open
          onOpenChange={(open) => {
            if (!open) setRemoving(false);
          }}
          title={t.removeDialogTitle}
          scope={<Chip>{t.scope(me.tenant.name)}</Chip>}
          effect={
            <Trans
              id="object-storage.remove-effect"
              comment="Effect line of the remove object storage confirmation. The placeholder is the bucket name, shown in bold."
            >
              This removes the object storage configuration that points to the
              bucket <ConfirmName className="font-semibold">{name}</ConfirmName>
              .
            </Trans>
          }
          consequences={[t.removeConsequenceStop, t.removeConsequenceKeep]}
          confirmLabel={t.removeConfirm}
          target={{ kind: "single", name: saved.bucket }}
          impact={{
            tenantCount: 1,
            cachedItemCount: 0,
            credentialLastUsedAt: null,
          }}
          error={
            removeError ? (
              <InlineAlert tone="error" insertion="dynamic">
                {removeError}
              </InlineAlert>
            ) : null
          }
          onError={(error) =>
            setRemoveError(t.removeFailed(describe(error).reason))
          }
          onConfirm={async () => {
            await remove.mutateAsync();
            toast.success(t.removed);
            setRemoving(false);
          }}
        />
      ) : null}
    </div>
  );
}
