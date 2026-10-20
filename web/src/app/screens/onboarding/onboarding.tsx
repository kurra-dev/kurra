import { useState, type FormEvent, type ReactNode } from "react";
import { Trans } from "@lingui/react/macro";

import { Avatar } from "@/components/avatar";
import { Button } from "@/components/button";
import {
  Field,
  FieldDescription,
  FieldFormScope,
  FieldLabel,
} from "@/components/field";
import { InlineAlert } from "@/components/inline-alert";
import { Spinner } from "@/components/loading-indicator";
import { TextInput } from "@/components/text-input";

import { APIError } from "../../lib/api";
import { useApiErrorCopy } from "../../lib/api-error-copy";
import { APP_BASE, SIGN_IN_PATH } from "../../lib/paths";
import {
  useOnboardingAcceptInvite,
  useOnboardingCreate,
  useOnboardingInfo,
} from "../../lib/queries/invites";
import { TenantName } from "../../lib/tenant-name";
import { Timestamp } from "../../lib/timestamp";
import type { OnboardingInfo } from "../../lib/types-invites";
import { useDocumentTitle } from "../../lib/use-document-title";
import { useOnboardingMessages } from "./onboarding.messages";

const DEFAULT_TENANT = "Production";

/** Full navigation: the session cookie was just set, so the app has to load from scratch. */
function enterApp() {
  window.location.assign(`${APP_BASE}/`);
}

function leaveToSignIn() {
  window.location.assign(SIGN_IN_PATH);
}

/** A 422 with no field list: the token itself was refused (used, invalid or expired). */
function tokenRefused(error: unknown): boolean {
  return (
    error instanceof APIError &&
    error.status === 422 &&
    !(error.details && error.details.length > 0)
  );
}

function InviteSentence({
  inviter,
  tenant,
  role,
}: {
  inviter: string;
  tenant: string;
  role: string;
}) {
  return (
    <Trans
      id="onboarding.invite-sentence"
      comment="Says who invited the person, to which tenant (a team or business unit, its name shown emphasized) and with which role (a named set of permissions). The first placeholder is an email address or the words An administrator."
    >
      {inviter} invited you to join the <TenantName>{tenant}</TenantName> tenant
      as {role}.
    </Trans>
  );
}

function CenteredCard({ children }: { children: ReactNode }) {
  return (
    <main
      data-slot="onboarding"
      className="flex min-h-screen items-center justify-center bg-bg-canvas p-6"
    >
      <div className="flex w-full max-w-form flex-col gap-5 rounded-panel border border-border-default bg-bg-surface p-6">
        {children}
      </div>
    </main>
  );
}

/** A dead end with one way out: the sign-in page. */
function DeadEnd({
  title,
  body,
  action,
}: {
  title: string;
  body: string;
  action: string;
}) {
  return (
    <CenteredCard>
      <div className="grid gap-2">
        <h1 className="m-0 text-page text-fg-default">{title}</h1>
        <p className="m-0 text-body text-fg-muted">{body}</p>
      </div>
      <div>
        <Button variant="primary" onClick={leaveToSignIn}>
          {action}
        </Button>
      </div>
    </CenteredCard>
  );
}

/**
 * Where the GitHub sign-in sends a browser that has no session and no organization yet. The signed token in the
 * address is the only authority here, and it works once, so nothing below lets a second request start while the
 * first is in flight or after it succeeded. See ./README.md.
 */
export function Onboarding({ token }: { token: string }) {
  const t = useOnboardingMessages();
  const info = useOnboardingInfo(token);

  // Before the page's own content paints.
  useDocumentTitle(t.documentTitle);

  if (token === "" || info.isError) {
    return (
      <DeadEnd
        title={t.invalidTitle}
        body={t.invalidBody}
        action={t.signInAgain}
      />
    );
  }
  if (!info.data) {
    return (
      <CenteredCard>
        <div className="flex items-center gap-2 text-body text-fg-muted">
          <Spinner size={20} label={t.loading} />
        </div>
      </CenteredCard>
    );
  }
  return <OnboardingBody token={token} info={info.data} />;
}

function OnboardingBody({
  token,
  info,
}: {
  token: string;
  info: OnboardingInfo;
}) {
  const t = useOnboardingMessages();
  const errorCopy = useApiErrorCopy();
  const accept = useOnboardingAcceptInvite();
  const create = useOnboardingCreate();

  const invite = info.pending_invite;
  const [wantsCreate, setWantsCreate] = useState(false);
  const [inviteGone, setInviteGone] = useState(false);
  const [expired, setExpired] = useState(false);
  // Set once a call succeeds and kept: the page is leaving, so no control comes back.
  const [entered, setEntered] = useState(false);
  const [acceptError, setAcceptError] = useState<string | null>(null);
  const [createError, setCreateError] = useState<string | null>(null);

  const [orgName, setOrgName] = useState("");
  const [tenantName, setTenantName] = useState(DEFAULT_TENANT);
  const [submitted, setSubmitted] = useState(false);
  const [serverFields, setServerFields] = useState<Record<string, string>>({});

  const busy = accept.isPending || create.isPending || entered;
  const showInvite = invite !== undefined && !inviteGone;
  const canCreate = info.can_create_organization !== false;
  const showCreate = canCreate && (!showInvite || wantsCreate);
  const showNoInvite = !canCreate && !showInvite;

  // The server's message is written for a person on 403 (no verified email); everything else uses the code's copy.
  const failureText = (error: unknown, quotaText?: string): string => {
    if (error instanceof APIError) {
      if (error.code === "quota_exceeded" && quotaText) return quotaText;
      if (error.code === "forbidden" && error.message) return error.message;
    }
    return errorCopy(error).reason;
  };

  if (expired) {
    return (
      <DeadEnd
        title={t.expiredTitle}
        body={t.expiredBody}
        action={t.signInAgain}
      />
    );
  }

  const onAccept = () => {
    if (!invite || busy) return;
    setAcceptError(null);
    accept.mutate(
      { token, invite_id: invite.id },
      {
        onSuccess: () => {
          setEntered(true);
          enterApp();
        },
        onError: (error) => {
          if (tokenRefused(error)) {
            setExpired(true);
          } else if (error instanceof APIError && error.status === 404) {
            // The invitation is gone but the sign-in is still good: creating an organization stays possible.
            setInviteGone(true);
          } else {
            setAcceptError(failureText(error, t.seatLimit));
          }
        },
      },
    );
  };

  const orgError =
    submitted && orgName.trim() === ""
      ? t.orgNameRequired
      : serverFields["org_name"];
  const tenantError =
    submitted && tenantName.trim() === ""
      ? t.tenantNameRequired
      : serverFields["tenant_name"];

  const onCreate = (event: FormEvent) => {
    event.preventDefault();
    if (busy) return;
    setSubmitted(true);
    setCreateError(null);
    setServerFields({});
    if (orgName.trim() === "" || tenantName.trim() === "") return;
    create.mutate(
      { token, org_name: orgName.trim(), tenant_name: tenantName.trim() },
      {
        onSuccess: () => {
          setEntered(true);
          enterApp();
        },
        onError: (error) => {
          if (tokenRefused(error)) {
            setExpired(true);
          } else if (error instanceof APIError && error.details?.length) {
            setServerFields(
              Object.fromEntries(
                error.details.map((d) => [d.field, d.message]),
              ),
            );
          } else {
            setCreateError(failureText(error));
          }
        },
      },
    );
  };

  const createTitle = info.has_existing_membership
    ? t.createTitleAnother
    : t.createTitleFirst;
  const createDescription = showInvite
    ? t.createDescriptionAfterInvite
    : info.has_existing_membership
      ? t.createDescriptionAnother
      : t.createDescriptionFirst;

  return (
    <CenteredCard>
      <div
        data-slot="onboarding-identity"
        className="flex items-center gap-3 border-b border-border-default pb-4"
      >
        <Avatar
          size="lg"
          name={info.name || info.login}
          src={info.avatar_url || undefined}
          paired
        />
        <div className="min-w-0">
          <p className="m-0 truncate text-body-strong text-fg-default">
            {t.signedInAs(info.login)}
          </p>
          <p className="m-0 text-small text-fg-muted">
            {info.has_existing_membership
              ? t.viaGithub
              : t.viaGithubNoOrganization}
          </p>
        </div>
      </div>

      {inviteGone ? (
        <InlineAlert
          tone="warning"
          insertion="dynamic"
          title={t.inviteGoneTitle}
        >
          {canCreate ? t.inviteGoneBody : t.inviteGoneBodyNoCreate}
        </InlineAlert>
      ) : null}

      {showInvite && invite ? (
        <section data-slot="onboarding-invite" className="grid gap-4">
          <div className="grid gap-2">
            <h1 className="m-0 text-page text-fg-default">{t.inviteTitle}</h1>
            <p className="m-0 text-body text-fg-default">
              <InviteSentence
                inviter={invite.invited_by_email || t.inviterFallback}
                tenant={invite.tenant_name}
                role={invite.role}
              />
            </p>
            <p className="m-0 flex flex-wrap items-center gap-x-1 text-small text-fg-muted">
              <span>{t.inviteExpires}</span>
              <Timestamp iso={invite.expires_at} />
            </p>
          </div>
          {acceptError ? (
            <InlineAlert
              tone="error"
              insertion="dynamic"
              title={t.acceptFailedTitle}
            >
              {acceptError}
            </InlineAlert>
          ) : null}
          <div className="grid gap-2">
            <Button
              variant="primary"
              data-action="accept-invite"
              loading={accept.isPending}
              disabled={busy && !accept.isPending}
              onClick={onAccept}
            >
              {t.acceptInvite}
            </Button>
            {canCreate && !wantsCreate ? (
              <Button
                variant="ghost"
                data-action="create-instead"
                disabled={busy}
                onClick={() => setWantsCreate(true)}
              >
                {t.createInstead}
              </Button>
            ) : null}
          </div>
        </section>
      ) : null}

      {showNoInvite ? (
        <section data-slot="onboarding-no-invite" className="grid gap-4">
          <div className="grid gap-2">
            <h1 className="m-0 text-page text-fg-default">{t.noInviteTitle}</h1>
            <p className="m-0 text-body text-fg-muted">{t.noInviteBody}</p>
          </div>
          <div>
            <Button variant="primary" onClick={leaveToSignIn}>
              {t.signInAgain}
            </Button>
          </div>
        </section>
      ) : null}

      {showCreate ? (
        <section data-slot="onboarding-create" className="grid gap-4">
          <div className="grid gap-2">
            {showInvite ? (
              <h2 className="m-0 text-section text-fg-default">
                {createTitle}
              </h2>
            ) : (
              <h1 className="m-0 text-page text-fg-default">{createTitle}</h1>
            )}
            <p className="m-0 text-body text-fg-muted">{createDescription}</p>
          </div>
          <form noValidate onSubmit={onCreate} className="grid gap-4">
            <FieldFormScope submitted={submitted} busy={busy}>
              <Field required error={orgError}>
                <FieldLabel>{t.orgNameLabel}</FieldLabel>
                <TextInput
                  name="org_name"
                  autoComplete="organization"
                  placeholder={t.orgNamePlaceholder}
                  value={orgName}
                  onValueChange={setOrgName}
                  disabled={busy}
                />
              </Field>
              <Field required error={tenantError}>
                <FieldLabel>{t.tenantNameLabel}</FieldLabel>
                <TextInput
                  name="tenant_name"
                  autoComplete="off"
                  value={tenantName}
                  onValueChange={setTenantName}
                  disabled={busy}
                />
                <FieldDescription>{t.tenantNameDescription}</FieldDescription>
              </Field>
            </FieldFormScope>
            {createError ? (
              <InlineAlert
                tone="error"
                insertion="dynamic"
                title={t.createFailedTitle}
              >
                {createError}
              </InlineAlert>
            ) : null}
            <Button
              type="submit"
              variant={showInvite ? "secondary" : "primary"}
              data-action="create-organization"
              loading={create.isPending}
              disabled={busy && !create.isPending}
            >
              {t.createSubmit}
            </Button>
          </form>
          {!showInvite && !info.has_existing_membership ? (
            <p
              data-slot="onboarding-join-note"
              className="m-0 rounded-control border border-border-default bg-bg-subtle p-3 text-small text-fg-muted"
            >
              {t.joinNote}
            </p>
          ) : null}
        </section>
      ) : null}
    </CenteredCard>
  );
}
