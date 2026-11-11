import type { MouseEvent, ReactNode } from "react";
import { Trans } from "@lingui/react/macro";
import { useRouter } from "@tanstack/react-router";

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
import { Link } from "@/components/link";
import { Spinner } from "@/components/loading-indicator";

import { useApiErrorCopy } from "../../../lib/api-error-copy";
import { APP_BASE } from "../../../lib/paths";
import { useSsoOrgRoleRules } from "../../../lib/queries/sso";
import { Timestamp } from "../../../lib/timestamp";
import type { SsoConnection } from "../../../lib/types-sso";
import { useOrgMembersMessages } from "../../org-members/org-members.messages";
import { ORG_ROLES_ANCHOR } from "../../org-members/org-roles-section";
import { PendingLinks } from "./pending-links";
import { daysUntil } from "./sso-model";
import { useSsoRulesMessages } from "./sso-rules.messages";
import { useSsoMessages } from "./sso.messages";

export interface ConnectionDrawerProps {
  orgId: string;
  orgName: string;
  connection: SsoConnection;
  zone: string;
  canWrite: boolean;
  /** The server's config file owns the connection: no connection change control is drawn. */
  configManaged?: boolean;
  /** The status change in flight. */
  toggling: boolean;
  onClose: () => void;
  onEdit: () => void;
  onRotate: () => void;
  onToggle: () => void;
  onDelete: () => void;
  /** Open the Link an account dialog; allowed on a config file's connection too. */
  onLink: () => void;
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

const ORG_ROLES_HREF = `${APP_BASE}/organization/members#${ORG_ROLES_ANCHOR}`;

const isPlainClick = (event: MouseEvent) =>
  event.button === 0 &&
  !event.metaKey &&
  !event.ctrlKey &&
  !event.shiftKey &&
  !event.altKey;

/** The organization roles the config file maps attribute values to, read-only. Nothing for any other connection. */
function OrgRoleRules({
  orgId,
  connection,
}: {
  orgId: string;
  connection: SsoConnection;
}) {
  const t = useSsoRulesMessages();
  const { roleName } = useOrgMembersMessages();
  const describe = useApiErrorCopy();
  const rules = useSsoOrgRoleRules(orgId, connection.id, connection.managed);
  // A screen rendered on its own (tests) has no router: the link then navigates in full.
  const router = useRouter({ warn: false }) as
    ReturnType<typeof useRouter> | undefined;
  const openRoles = (event: MouseEvent<HTMLAnchorElement>) => {
    if (!router || !isPlainClick(event)) return;
    event.preventDefault();
    void router.navigate({
      to: "/organization/members",
      hash: ORG_ROLES_ANCHOR,
    });
  };
  if (!connection.managed) return null;
  let body: ReactNode;
  if (rules.isPending) body = <Spinner label={t.orgRolesLoading} />;
  else if (rules.isError)
    body = (
      <InlineAlert tone="error" insertion="dynamic">
        <strong>{t.orgRolesLoadFailed}</strong>{" "}
        <span>{describe(rules.error).reason}</span>{" "}
        <Button type="button" onClick={() => void rules.refetch()}>
          {t.retry}
        </Button>
      </InlineAlert>
    );
  else if (rules.data.length === 0)
    body = <p className="m-0 text-small text-fg-muted">{t.orgRolesEmpty}</p>;
  else
    body = (
      <ul
        aria-labelledby="sso-org-roles-heading"
        className="m-0 grid list-none gap-1 p-0"
      >
        {rules.data.map((r) => {
          const attribute = r.attribute;
          const value = r.value;
          const role = roleName(r.org_role);
          return (
            <li
              key={`${r.attribute}\u0000${r.value}\u0000${r.org_role}`}
              className="min-w-0 wrap-anywhere text-mono"
            >
              <Trans
                id="org-settings.sso.rules.org-role-row"
                comment="One organization role rule, such as groups contains kurra-admins → Owner. The placeholders are the attribute, the value it must hold and the organization role, which links to what that role can do."
              >
                {attribute} contains {value} →{" "}
                <Link href={ORG_ROLES_HREF} onClick={openRoles}>
                  {role}
                </Link>
              </Trans>
            </li>
          );
        })}
      </ul>
    );
  return (
    <section
      aria-labelledby="sso-org-roles-heading"
      data-slot="sso-org-roles"
      className="grid min-w-0 gap-2"
    >
      <h3
        id="sso-org-roles-heading"
        className="m-0 text-body-strong text-fg-default"
      >
        {t.orgRolesHeading}
      </h3>
      {body}
    </section>
  );
}

/**
 * One connection beside the list: what it is, the values to enter at the identity provider (each with a copy
 * control) and, for the config file's connection, the organization roles it gives. The secret is never shown: only
 * that one is stored.
 */
export function ConnectionDrawer({
  orgId,
  orgName,
  connection: c,
  zone,
  canWrite,
  configManaged = false,
  toggling,
  onClose,
  onEdit,
  onRotate,
  onToggle,
  onDelete,
  onLink,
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
              <span className="flex flex-wrap items-center gap-2">
                <Badge>{c.enabled ? t.statusActive : t.statusDisabled}</Badge>
                {c.managed ? (
                  <Badge variant="outline" data-slot="sso-managed-badge">
                    {t.managedBadge}
                  </Badge>
                ) : null}
              </span>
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

          <OrgRoleRules orgId={orgId} connection={c} />

          <PendingLinks
            orgId={orgId}
            connection={c}
            zone={zone}
            canWrite={canWrite}
            onLink={onLink}
          />
        </DrawerBody>
        {configManaged ? null : (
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
        )}
      </DrawerContent>
    </Drawer>
  );
}
