import { Badge } from "@/components/badge";
import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
import {
  DescriptionList,
  DescriptionListItem,
} from "@/components/description-list";
import {
  Drawer,
  DrawerBody,
  DrawerContent,
  DrawerDescription,
  DrawerFooter,
  DrawerHeader,
  DrawerTitle,
} from "@/components/drawer";
import { InlineAlert } from "@/components/inline-alert";
import { EMPTY_VALUE } from "@/hooks";

import { Timestamp } from "../../../lib/timestamp";
import type {
  TrustPolicy,
  WorkloadProvider,
} from "../../../lib/types-workload-identity";
import type { RowGates } from "./columns";
import { TestPanel } from "./test-panel";
import { exchangeUrl, shortId } from "./workload-identity-model";
import { useWorkloadIdentityMessages } from "./workload-identity.messages";

export interface PolicyDrawerProps {
  policy: TrustPolicy;
  orgId: string;
  orgName: string;
  zone: string;
  providers: readonly WorkloadProvider[] | undefined;
  /** Registry names by id, for the tenant the person works in; other tenants' registries show by id. */
  registryNames: ReadonlyMap<string, string>;
  /** Whether the registry names are those of this policy's tenant. */
  namesApply: boolean;
  gates: RowGates;
  onClose: () => void;
  onEdit: () => void;
  onDelete: () => void;
}

const reason = (why: string | undefined) =>
  why ? { unavailable: { reason: why } } : {};

/**
 * One policy, inspected beside the list (a non-modal inspector at 1280 and wider): what it trusts, who it runs as, what
 * its token can do, what a CI job needs to ask for a token, and a test of sample job details. Edit and Delete are in the
 * footer.
 */
export function PolicyDrawer({
  policy,
  orgId,
  orgName,
  zone,
  providers,
  registryNames,
  namesApply,
  gates,
  onClose,
  onEdit,
  onDelete,
}: PolicyDrawerProps) {
  const t = useWorkloadIdentityMessages();
  const provider = providers?.find((p) => p.id === policy.provider);
  const none = <span className="text-fg-muted">{t.anyValue}</span>;
  const url = exchangeUrl(window.location.origin, orgId);
  return (
    <Drawer
      variant="inspector"
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DrawerContent data-slot="policy-drawer" dismissOnOutsidePress>
        <DrawerHeader scope={<Chip>{t.deleteScope(orgName)}</Chip>}>
          <DrawerTitle>
            <span className="text-mono wrap-anywhere">{policy.repository}</span>
          </DrawerTitle>
          <DrawerDescription>{t.drawerDescription}</DrawerDescription>
        </DrawerHeader>
        <DrawerBody>
          {policy.service_principal_deleted ? (
            <InlineAlert tone="warning" insertion="static">
              {t.deadBanner}
            </InlineAlert>
          ) : null}
          <DescriptionList variant="stacked">
            <DescriptionListItem term={t.factProvider}>
              {provider?.display_name ?? t.unknownProvider(policy.provider)}
            </DescriptionListItem>
            <DescriptionListItem
              term={provider?.repository.label ?? t.condition("repository")}
              mono
            >
              <span className="wrap-anywhere">{policy.repository}</span>
            </DescriptionListItem>
            <DescriptionListItem term={provider?.ref.label ?? t.factRef} mono>
              {policy.ref ? (
                <span className="wrap-anywhere">{policy.ref}</span>
              ) : (
                none
              )}
            </DescriptionListItem>
            {provider === undefined || provider.environment ? (
              <DescriptionListItem
                term={provider?.environment?.label ?? t.factEnvironment}
                mono
              >
                {policy.environment ? (
                  <span className="wrap-anywhere">{policy.environment}</span>
                ) : (
                  none
                )}
              </DescriptionListItem>
            ) : null}
            {policy.repository_id || policy.repository_owner_id ? (
              <DescriptionListItem term={t.boundTag}>
                <span className="grid gap-1">
                  <span className="text-mono">
                    {t.factRepositoryId}: {policy.repository_id || EMPTY_VALUE}
                  </span>
                  <span className="text-mono">
                    {t.factOwnerId}: {policy.repository_owner_id || EMPTY_VALUE}
                  </span>
                  <span className="text-small text-fg-muted">
                    {t.boundNote}
                  </span>
                </span>
              </DescriptionListItem>
            ) : null}
            <DescriptionListItem term={t.factTenant}>
              {policy.tenant_name || EMPTY_VALUE}
            </DescriptionListItem>
            <DescriptionListItem term={t.factPrincipal}>
              <span className="flex min-w-0 flex-wrap items-center gap-2">
                <span className="wrap-anywhere">
                  {policy.service_principal_deleted
                    ? t.deletedPrincipal
                    : policy.service_principal_name || EMPTY_VALUE}
                </span>
                {policy.service_principal_deleted ? (
                  <Badge>{t.deadTag}</Badge>
                ) : null}
              </span>
            </DescriptionListItem>
            <DescriptionListItem term={t.factPermissions}>
              <ul className="m-0 flex list-none flex-wrap gap-x-3 gap-y-1 p-0">
                {policy.permissions.map((k) => (
                  <li key={k}>
                    <code className="text-mono">{k}</code>
                  </li>
                ))}
              </ul>
            </DescriptionListItem>
            <DescriptionListItem term={t.factRegistries}>
              {policy.registry_scope === "all" ? (
                t.allRegistries
              ) : (
                <ul className="m-0 grid list-none gap-1 p-0">
                  {policy.registry_ids.map((id) => (
                    <li key={id} className="wrap-anywhere">
                      {(namesApply ? registryNames.get(id) : undefined) ??
                        t.unknownRegistry(shortId(id))}
                    </li>
                  ))}
                </ul>
              )}
            </DescriptionListItem>
            <DescriptionListItem term={t.factCreated}>
              <Timestamp iso={policy.created_at} timeZone={zone} />
            </DescriptionListItem>
            <DescriptionListItem term={t.factCreatedBy}>
              <span className="wrap-anywhere">
                {policy.created_by_email || EMPTY_VALUE}
              </span>
            </DescriptionListItem>
            <DescriptionListItem
              term={t.factId}
              mono
              copy={{ value: policy.id, label: t.copyId }}
            >
              {policy.id}
            </DescriptionListItem>
          </DescriptionList>

          <section aria-labelledby="wi-use-heading" className="mt-6 grid gap-3">
            <h3 id="wi-use-heading" className="m-0 text-body font-semibold">
              {t.useHeading}
            </h3>
            {provider ? (
              <>
                <p className="m-0 text-small text-fg-muted">{t.useIntro}</p>
                <DescriptionList variant="stacked">
                  <DescriptionListItem
                    term={t.useExchange}
                    mono
                    copy={{ value: url, label: t.copyValue(t.useExchange) }}
                  >
                    <span className="wrap-anywhere">{url}</span>
                  </DescriptionListItem>
                  <DescriptionListItem
                    term={t.useProviderId}
                    mono
                    copy={{
                      value: provider.id,
                      label: t.copyValue(t.useProviderId),
                    }}
                  >
                    {provider.id}
                  </DescriptionListItem>
                  <DescriptionListItem
                    term={t.useAudience}
                    mono
                    copy={{
                      value: provider.audience,
                      label: t.copyValue(t.useAudience),
                    }}
                  >
                    <span className="wrap-anywhere">{provider.audience}</span>
                  </DescriptionListItem>
                  <DescriptionListItem
                    term={t.useIssuer}
                    mono
                    {...(provider.issuer_is_pattern
                      ? {}
                      : {
                          copy: {
                            value: provider.issuer,
                            label: t.copyValue(t.useIssuer),
                          },
                        })}
                  >
                    <span className="wrap-anywhere">{provider.issuer}</span>
                  </DescriptionListItem>
                  <DescriptionListItem term={t.useSubject} mono>
                    <span className="wrap-anywhere">
                      {provider.example_subject}
                    </span>
                  </DescriptionListItem>
                </DescriptionList>
              </>
            ) : (
              <p className="m-0 text-small text-fg-muted">{t.useUnavailable}</p>
            )}
          </section>

          <section
            aria-labelledby="wi-test-heading"
            className="mt-6 grid gap-3"
          >
            <h3 id="wi-test-heading" className="m-0 text-body font-semibold">
              {t.testHeading}
            </h3>
            <TestPanel
              key={policy.id}
              orgId={orgId}
              policy={policy}
              provider={provider}
            />
          </section>
        </DrawerBody>
        <DrawerFooter>
          <Button
            variant="danger"
            aria-haspopup="dialog"
            onClick={onDelete}
            {...reason(gates.delete)}
          >
            {t.deleteAction}
          </Button>
          <Button
            variant="primary"
            aria-haspopup="dialog"
            onClick={onEdit}
            {...reason(gates.edit)}
          >
            {t.editAction}
          </Button>
        </DrawerFooter>
      </DrawerContent>
    </Drawer>
  );
}
