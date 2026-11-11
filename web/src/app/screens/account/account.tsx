import { useState } from "react";

import { resolveZone } from "@/components/datetime-picker";
import { AnchorNav } from "@/components/anchor-nav";
import { Button } from "@/components/button";
import type { NavigationBlocker } from "@/components/create-edit-form";
import { InlineAlert } from "@/components/inline-alert";
import { Spinner } from "@/components/loading-indicator";
import {
  PageHeader,
  PageHeaderDescription,
  PageHeaderTitle,
} from "@/components/page-header";
import { StickyScope } from "@/components/sticky-regions";

import { useApiErrorCopy } from "../../lib/api-error-copy";
import { useAuth } from "../../lib/auth";
import { useCreateMyToken } from "../../lib/queries/account";
import { usePermissionCatalog } from "../../lib/queries/roles";
import type { MyToken } from "../../lib/types-account";
import { useDocumentTitle } from "../../lib/use-document-title";
import { useTimeZonePreference } from "../../lib/use-time-zone";
import { useAccountMessages } from "./account.messages";
import type { AccountSearch } from "./account-state";
import { Appearance } from "./appearance";
import { InvitationsSection } from "./invitations";
import { MyActivitySection } from "./my-activity";
import { Profile } from "./profile";
import { Section } from "./section";
import { SessionsSection } from "./sessions";
import { TokenForm } from "./token-form";
import { policyFromMe } from "./token-lifetime";
import { TOKENS_SELF } from "./token-model";
import { TokenReveal } from "./token-reveal";
import { TokensSection } from "./tokens";
import { useTokenMessages } from "./tokens.messages";

const ROUTE_KEY = "account";

export interface AccountProps {
  search: AccountSearch;
  onSearchChange: (
    patch: AccountSearch,
    options?: { replace?: boolean },
  ) => void;
  /** The router's blocker: leaving the create token page with unsaved changes asks first. */
  navigationBlocker?: NavigationBlocker;
}

/**
 * The signed-in person's own account: profile, appearance, personal tokens, browser sessions and recent activity.
 * One long page with a right-hand section list (anchor-nav) rather than tabs: the sections are short, and every one is
 * reachable by its heading. Creating a token is a form with far more than five controls, so it is a page of its own
 * (CEF-01) that replaces the sections while it is open. Every route it calls is self service; only creating a personal
 * token needs a permission (tokens:self). See ./README.md.
 */
export function Account({
  search,
  onSearchChange,
  navigationBlocker,
}: AccountProps) {
  const t = useAccountMessages();
  const tokenCopy = useTokenMessages();
  const { me } = useAuth();
  const [zone, setZone] = useTimeZonePreference();
  const iana = resolveZone(zone);
  /** The token just created, until its secret has been shown and dismissed. */
  const [created, setCreated] = useState<MyToken | null>(null);

  const formOpen = search.form === "token";
  const documentTitle = formOpen
    ? tokenCopy.formDocumentTitle
    : t.documentTitle;

  // Before the header's own effect checks the title (PGH-05).
  useDocumentTitle(documentTitle);

  const closeForm = () => onSearchChange({}, { replace: true });
  const reveal =
    created && me.tenant ? (
      <TokenReveal
        token={created}
        tenantName={me.tenant.name}
        zone={iana}
        onDone={() => setCreated(null)}
      />
    ) : null;

  if (formOpen) {
    return (
      <div
        data-slot="account-token-form"
        className="flex min-w-0 flex-col gap-4"
      >
        <PageHeader variant="object" routeKey={ROUTE_KEY}>
          <PageHeaderTitle>{tokenCopy.formTitle}</PageHeaderTitle>
          <PageHeaderDescription>
            {tokenCopy.formDescription}
          </PageHeaderDescription>
        </PageHeader>
        <CreateTokenBody
          {...(navigationBlocker ? { navigationBlocker } : {})}
          onCancel={closeForm}
          onCreated={(token) => {
            setCreated(token);
            closeForm();
          }}
        />
        {reveal}
      </div>
    );
  }

  const SECTIONS = [
    { id: "profile", label: t.sectionProfile },
    { id: "invitations", label: t.sectionInvitations },
    { id: "appearance", label: t.sectionAppearance },
    { id: "tokens", label: t.sectionTokens },
    { id: "sessions", label: t.sectionSessions },
    { id: "activity", label: t.sectionActivity },
  ] as const;

  return (
    <div data-slot="account" className="flex min-w-0 flex-col gap-4 pb-24">
      <PageHeader variant="list" routeKey={ROUTE_KEY}>
        <PageHeaderTitle>{t.pageTitle}</PageHeaderTitle>
        <PageHeaderDescription>{t.description}</PageHeaderDescription>
      </PageHeader>

      <div className="grid min-w-0 items-start gap-6 @cq-lg/vp:grid-cols-[minmax(0,1fr)_var(--anchor-w)] @cq-lg/vp:gap-8">
        <div className="self-stretch @cq-lg/vp:order-2">
          <AnchorNav
            // Below whatever is stuck above it (the top bar, and the condensed page header once it shows), with a gap.
            className="top-[calc(var(--x-sticky-stack-h,var(--topbar-h,0px))+var(--space-4))] max-h-[calc(100dvh-var(--x-topbar-h,0px)-var(--x-sticky-stack-h,var(--topbar-h,0px))-var(--space-8))]"
            items={[
              SECTIONS[0],
              SECTIONS[1],
              SECTIONS[2],
              SECTIONS[3],
              SECTIONS[4],
              ...(me.tenant ? [SECTIONS[5]] : []),
            ]}
          />
        </div>
        <div className="grid min-w-0 gap-2 @cq-lg/vp:order-1">
          <Section id="profile" title={t.sectionProfile}>
            <Profile />
          </Section>
          <InvitationsSection zone={iana} />
          <Section id="appearance" title={t.sectionAppearance}>
            <Appearance zone={zone} onZoneChange={setZone} />
          </Section>
          {me.tenant ? (
            <TokensSection
              zone={iana}
              onCreate={() => onSearchChange({ form: "token" })}
            />
          ) : (
            <Section id="tokens" title={t.sectionTokens}>
              <InlineAlert tone="info">{t.tokensNeedTenant}</InlineAlert>
            </Section>
          )}
          <SessionsSection zone={iana} />
          {/* Your activity is read from a tenant, like your tokens. */}
          {me.tenant ? (
            <MyActivitySection
              zone={iana}
              zonePreference={zone}
              onZoneChange={setZone}
            />
          ) : null}
        </div>
      </div>
      {reveal}
    </div>
  );
}

/** Loads what the form needs (the permission catalog) and draws it, or the reason it can't. */
function CreateTokenBody({
  navigationBlocker,
  onCancel,
  onCreated,
}: {
  navigationBlocker?: NavigationBlocker;
  onCancel: () => void;
  onCreated: (token: MyToken) => void;
}) {
  const t = useAccountMessages();
  const tokenCopy = useTokenMessages();
  const apiCopy = useApiErrorCopy();
  const { me } = useAuth();
  const canCreate = me.permissions.includes(TOKENS_SELF);
  const catalog = usePermissionCatalog(canCreate && me.tenant !== null);
  const create = useCreateMyToken();

  if (!me.tenant) {
    return (
      <InlineAlert
        tone="info"
        action={{ label: tokenCopy.backToAccount, onClick: onCancel }}
      >
        {t.tokensNeedTenant}
      </InlineAlert>
    );
  }
  if (!canCreate) {
    return (
      <InlineAlert
        tone="info"
        title={tokenCopy.formNoSelfTitle}
        action={{ label: tokenCopy.backToAccount, onClick: onCancel }}
      >
        {tokenCopy.selfMissing}
      </InlineAlert>
    );
  }
  if (catalog.isError) {
    return (
      <InlineAlert tone="error" insertion="dynamic">
        <strong>{tokenCopy.catalogLoadFailed}.</strong>{" "}
        <span>{apiCopy(catalog.error).reason}</span>{" "}
        <Button onClick={() => void catalog.refetch()}>
          {tokenCopy.retry}
        </Button>
      </InlineAlert>
    );
  }
  if (!catalog.data) {
    return (
      <div className="flex min-h-40 items-center justify-center">
        <Spinner label={tokenCopy.loadingPermissions} />
      </div>
    );
  }
  return (
    <StickyScope>
      <TokenForm
        catalog={catalog.data}
        held={me.permissions}
        tenantId={me.tenant.id}
        tenantName={me.tenant.name}
        policy={policyFromMe(me)}
        {...(navigationBlocker ? { navigationBlocker } : {})}
        onCreate={(input) => create.mutateAsync(input)}
        onCancel={onCancel}
        onCreated={onCreated}
      />
    </StickyScope>
  );
}
