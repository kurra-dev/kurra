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

import { Timestamp } from "../../../lib/timestamp";
import type { SsoConnection, SsoMappingRule } from "../../../lib/types-sso";
import { Evaluator } from "./evaluator";
import { MappingEditor } from "./mapping-editor";
import { daysUntil } from "./sso-model";
import type { TenantOption } from "./sso-pickers";
import { useSsoMessages } from "./sso.messages";

export interface ConnectionDrawerProps {
  orgId: string;
  orgName: string;
  connection: SsoConnection;
  tenants: readonly TenantOption[] | undefined;
  zone: string;
  canWrite: boolean;
  /** The status change in flight. */
  toggling: boolean;
  onClose: () => void;
  onEdit: () => void;
  onChangeDefault: () => void;
  onRotate: () => void;
  onToggle: () => void;
  onDelete: () => void;
  onAddMapping: (prefill?: { attribute: string; value: string }) => void;
  onRemoveMapping: (rule: SsoMappingRule) => void;
}

/** A value to copy into the identity provider. */
function ProviderValue({
  term,
  value,
  copyLabel,
}: {
  term: string;
  value: string;
  copyLabel: string;
}) {
  return (
    <DescriptionListItem term={term} mono copy={{ value, label: copyLabel }}>
      <span className="wrap-anywhere">{value}</span>
    </DescriptionListItem>
  );
}

/**
 * One connection beside the list: what it is, the values to enter at the identity provider (each with a copy control),
 * the mapping editor and the access tester. The secret is never shown: only that one is stored.
 */
export function ConnectionDrawer({
  orgId,
  orgName,
  connection: c,
  tenants,
  zone,
  canWrite,
  toggling,
  onClose,
  onEdit,
  onChangeDefault,
  onRotate,
  onToggle,
  onDelete,
  onAddMapping,
  onRemoveMapping,
}: ConnectionDrawerProps) {
  const t = useSsoMessages();
  const gate = canWrite ? {} : { unavailable: { reason: t.readOnlyReason } };
  const days = daysUntil(c.saml_idp_cert_expires_at, new Date());
  return (
    <Drawer
      variant="inspector"
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DrawerContent data-slot="sso-drawer" dismissOnOutsidePress>
        <DrawerHeader scope={<Chip>{t.scope(orgName)}</Chip>}>
          <DrawerTitle>{c.name}</DrawerTitle>
          <DrawerDescription>{t.drawerDescription}</DrawerDescription>
        </DrawerHeader>
        <DrawerBody>
          {!c.enabled ? (
            <InlineAlert tone="warning" insertion="static">
              {t.disabledBanner}
            </InlineAlert>
          ) : null}

          <DescriptionList variant="stacked">
            <DescriptionListItem term={t.factType}>
              {c.protocol === "oidc" ? t.typeOidc : t.typeSaml}
            </DescriptionListItem>
            <DescriptionListItem term={t.factStatus}>
              <Badge>{c.enabled ? t.statusActive : t.statusDisabled}</Badge>
            </DescriptionListItem>
            {c.protocol === "oidc" ? (
              <>
                <DescriptionListItem term={t.factIssuer} mono>
                  <span className="wrap-anywhere">{c.oidc_issuer}</span>
                </DescriptionListItem>
                <DescriptionListItem term={t.factClientId} mono>
                  <span className="wrap-anywhere">{c.oidc_client_id}</span>
                </DescriptionListItem>
                <DescriptionListItem term={t.factScopes} mono>
                  {(c.oidc_scopes ?? []).join(" ")}
                </DescriptionListItem>
                <DescriptionListItem term={t.factSecret}>
                  {c.has_client_secret ? t.secretStored : t.secretMissing}
                </DescriptionListItem>
              </>
            ) : (
              <>
                <DescriptionListItem term={t.factSamlUrl} mono>
                  <span className="wrap-anywhere">{c.saml_idp_sso_url}</span>
                </DescriptionListItem>
                <DescriptionListItem term={t.factSamlEntity} mono>
                  <span className="wrap-anywhere">{c.saml_idp_entity_id}</span>
                </DescriptionListItem>
                <DescriptionListItem term={t.factCert}>
                  {days === undefined ? (
                    "-"
                  ) : days < 0 ? (
                    t.certExpired
                  ) : (
                    <span className="grid gap-1">
                      <span>{t.certValid(days)}</span>
                      <Timestamp
                        iso={c.saml_idp_cert_expires_at}
                        timeZone={zone}
                        format="date"
                      />
                    </span>
                  )}
                </DescriptionListItem>
              </>
            )}
            <DescriptionListItem term={t.factCreated}>
              <Timestamp iso={c.created_at} timeZone={zone} />
            </DescriptionListItem>
            <DescriptionListItem
              term={t.factId}
              mono
              copy={{ value: c.id, label: t.copyId }}
            >
              {c.id}
            </DescriptionListItem>
          </DescriptionList>

          <section
            aria-labelledby="sso-provider-heading"
            data-slot="sso-provider-values"
            className="grid min-w-0 gap-2"
          >
            <h3
              id="sso-provider-heading"
              className="m-0 text-body-strong text-fg-default"
            >
              {t.providerHeading}
            </h3>
            <p className="m-0 text-small text-fg-muted">{t.providerHelp}</p>
            <DescriptionList variant="stacked">
              {c.callback_url ? (
                <ProviderValue
                  term={t.urlCallback}
                  value={c.callback_url}
                  copyLabel={t.copyValue(t.urlCallback)}
                />
              ) : null}
              {c.acs_url ? (
                <ProviderValue
                  term={t.urlAcs}
                  value={c.acs_url}
                  copyLabel={t.copyValue(t.urlAcs)}
                />
              ) : null}
              {c.saml_sp_entity_id ? (
                <ProviderValue
                  term={t.urlSpEntity}
                  value={c.saml_sp_entity_id}
                  copyLabel={t.copyValue(t.urlSpEntity)}
                />
              ) : null}
              {c.metadata_url ? (
                <ProviderValue
                  term={t.urlMetadata}
                  value={c.metadata_url}
                  copyLabel={t.copyValue(t.urlMetadata)}
                />
              ) : null}
              <ProviderValue
                term={t.urlLogin}
                value={c.login_url}
                copyLabel={t.copyValue(t.urlLogin)}
              />
            </DescriptionList>
          </section>

          <MappingEditor
            orgId={orgId}
            connection={c}
            canWrite={canWrite}
            tenants={tenants}
            onAdd={onAddMapping}
            onRemove={onRemoveMapping}
            onChangeDefault={onChangeDefault}
          />
          <Evaluator orgId={orgId} connectionId={c.id} tenants={tenants} />
        </DrawerBody>
        <DrawerFooter>
          <Button
            variant="danger"
            aria-haspopup="dialog"
            onClick={onDelete}
            {...gate}
          >
            {t.deleteAction}
          </Button>
          <Button onClick={onToggle} loading={toggling} {...gate}>
            {c.enabled ? t.disableAction : t.enableAction}
          </Button>
          {c.protocol === "oidc" ? (
            <Button aria-haspopup="dialog" onClick={onRotate} {...gate}>
              {t.secretAction}
            </Button>
          ) : null}
          <Button aria-haspopup="dialog" onClick={onEdit} {...gate}>
            {t.editAction}
          </Button>
        </DrawerFooter>
      </DrawerContent>
    </Drawer>
  );
}
