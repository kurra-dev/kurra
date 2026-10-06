import { Avatar } from "@/components/avatar";
import { Badge } from "@/components/badge";
import {
  DescriptionList,
  DescriptionListItem,
} from "@/components/description-list";
import { Panel, PanelBody } from "@/components/panel";

import { useAuth } from "../../lib/auth";
import { useOrgMembersMessages } from "../org-members/org-members.messages";
import { useAccountMessages } from "./account.messages";

/** Who you are, read only: the identity comes from the sign-in provider, and the API has no endpoint to change it. */
export function Profile() {
  const t = useAccountMessages();
  const orgMembers = useOrgMembersMessages();
  const { me } = useAuth();
  const name = me.name || me.login || me.tenant.name;
  return (
    <Panel aria-label={t.profileLabel} data-slot="account-profile">
      <PanelBody className="grid gap-4">
        <div className="flex min-w-0 items-center gap-3">
          <Avatar size="lg" name={name} src={me.avatar_url} paired />
          <div className="min-w-0">
            <p className="m-0 truncate text-body-strong text-fg-default">
              {name}
            </p>
            {me.login && me.login !== name ? (
              <p className="m-0 truncate text-small text-fg-muted">
                {me.login}
              </p>
            ) : null}
          </div>
        </div>
        <DescriptionList variant="grid">
          <DescriptionListItem term={t.termName}>{me.name}</DescriptionListItem>
          <DescriptionListItem term={t.termUsername} mono>
            {me.login}
          </DescriptionListItem>
          <DescriptionListItem
            term={t.termUserId}
            mono
            copy={{ value: me.user_id, label: t.copyUserId }}
          >
            {me.user_id}
          </DescriptionListItem>
          <DescriptionListItem term={t.termOrganization}>
            {me.organization.name}
          </DescriptionListItem>
          {/* An older server sends no org_role: the row is left out rather than guessed. */}
          {me.org_role !== undefined ? (
            <DescriptionListItem term={t.termOrgRole}>
              {me.org_role ? (
                <Badge>{orgMembers.roleName(me.org_role)}</Badge>
              ) : (
                t.noOrgRole
              )}
            </DescriptionListItem>
          ) : null}
          <DescriptionListItem term={t.termTenant}>
            {me.tenant.name}
          </DescriptionListItem>
          <DescriptionListItem term={t.termRole}>
            <Badge>{me.role}</Badge>
          </DescriptionListItem>
        </DescriptionList>
        <p className="m-0 text-small text-fg-muted">{t.profileNote}</p>
      </PanelBody>
    </Panel>
  );
}
