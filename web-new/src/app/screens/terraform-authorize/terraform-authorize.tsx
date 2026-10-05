import {
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type ReactNode,
} from "react";

import { Avatar } from "@/components/avatar";
import { Badge } from "@/components/badge";
import { Button } from "@/components/button";
import {
  DescriptionList,
  DescriptionListItem,
} from "@/components/description-list";
import { Field, FieldDescription, FieldLabel } from "@/components/field";
import { InlineAlert } from "@/components/inline-alert";
import { Spinner } from "@/components/loading-indicator";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
} from "@/components/select";

import { APIError } from "../../lib/api";
import { useApiErrorCopy } from "../../lib/api-error-copy";
import { useAuth } from "../../lib/auth";
import { APP_BASE, goToSignIn } from "../../lib/paths";
import { shellApi, useMyTenantsInOrg } from "../../lib/queries/shell";
import { useTerraformAuthorize } from "../../lib/queries/terraform";
import {
  approvedTarget,
  checkRequest,
  deniedTarget,
  type AuthorizeRequest,
  type RequestProblem,
} from "./request";
import { useTerraformAuthorizeMessages } from "./terraform-authorize.messages";

function CenteredCard({ children }: { children: ReactNode }) {
  return (
    <main
      data-slot="terraform-authorize"
      className="flex min-h-screen items-center justify-center bg-bg-canvas p-6"
    >
      <div className="flex w-full max-w-form flex-col gap-5 rounded-panel border border-border-default bg-bg-surface p-6">
        {children}
      </div>
    </main>
  );
}

function useDocumentTitle(title: string) {
  // Before the page's own content paints.
  useLayoutEffect(() => {
    const previous = document.title;
    document.title = title;
    return () => {
      document.title = previous;
    };
  }, [title]);
}

/** A request that cannot be used: no consent is shown and nothing is navigated to. */
function InvalidRequest({ problem }: { problem: RequestProblem | "refused" }) {
  const t = useTerraformAuthorizeMessages();
  useDocumentTitle(t.documentTitle);
  const body = {
    missing: t.invalidMissing,
    client: t.invalidClient,
    pkce: t.invalidPkce,
    callback: t.invalidCallback,
    refused: t.invalidRefused,
  }[problem];
  return (
    <CenteredCard>
      <div className="grid gap-2">
        <h1 className="m-0 text-page text-fg-default">{t.invalidTitle}</h1>
        <p
          data-slot="terraform-authorize-invalid"
          className="m-0 text-body text-fg-muted"
        >
          {body}
        </p>
      </div>
      <div>
        <Button
          variant="secondary"
          onClick={() => window.location.assign(`${APP_BASE}/`)}
        >
          {t.openConsole}
        </Button>
      </div>
    </CenteredCard>
  );
}

/**
 * The browser step of `terraform login` and `tofu login`: a signed-in person approves or denies, and the browser
 * hands the answer to the command line's listener on this computer. See ./README.md.
 */
export function TerraformAuthorize({ search }: { search: AuthorizeRequest }) {
  const checked = checkRequest(search);
  if (!checked.ok) return <InvalidRequest problem={checked.problem} />;
  return (
    <Consent
      request={checked.request}
      registryHost={checked.registryHost}
      callbackHost={checked.callbackHost}
    />
  );
}

function Consent({
  request,
  registryHost,
  callbackHost,
}: {
  request: AuthorizeRequest;
  registryHost: string | null;
  callbackHost: string;
}) {
  const t = useTerraformAuthorizeMessages();
  const errorCopy = useApiErrorCopy();
  const { me } = useAuth();
  const authorize = useTerraformAuthorize();
  const tenants = useMyTenantsInOrg(me.organization.id);
  useDocumentTitle(t.documentTitle);

  const [done, setDone] = useState<"approved" | "denied" | null>(null);
  const [refused, setRefused] = useState(false);
  const [failure, setFailure] = useState<{
    title: string;
    body: string;
  } | null>(null);
  const [switching, setSwitching] = useState(false);

  // The page's own heading takes focus: a screen reader starts at the question, and Enter cannot approve by accident.
  const heading = useRef<HTMLHeadingElement>(null);
  useLayoutEffect(() => {
    heading.current?.focus();
  }, []);
  // A failure takes focus (the alert is a focusable summary), so a keyboard user lands on what went wrong.
  const failureAlert = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (failure) failureAlert.current?.focus();
  }, [failure]);

  const busy = authorize.isPending || done !== null || switching;
  const name = me.name || me.login || me.tenant.name;
  const tenantList = tenants.data ?? [];
  const lifetime = me.token_lifetime;

  const onAuthorize = () => {
    if (busy) return;
    setFailure(null);
    authorize.mutate(request, {
      onSuccess: (answer) => {
        const target = approvedTarget(request, answer.redirect_uri);
        if (target === null) {
          setFailure({
            title: t.authorizeFailedTitle,
            body: t.handOffFailedBody,
          });
          return;
        }
        setDone("approved");
        window.location.assign(target);
      },
      onError: (error) => {
        if (error instanceof APIError && error.status === 401) {
          // The session ended while the page was open: sign in again and come back to this same request.
          goToSignIn();
          return;
        }
        if (
          error instanceof APIError &&
          (error.status === 400 || error.status === 422)
        ) {
          setRefused(true);
          return;
        }
        // The server's own message is written for a person on 403 (signed in to another tenant than the registry's).
        const body =
          error instanceof APIError &&
          error.code === "forbidden" &&
          error.message
            ? error.message
            : errorCopy(error).reason;
        setFailure({ title: t.authorizeFailedTitle, body });
      },
    });
  };

  const onDeny = () => {
    if (busy) return;
    setFailure(null);
    const target = deniedTarget(request);
    if (target === null) {
      setFailure({ title: t.deniedFailedTitle, body: t.deniedFailedBody });
      return;
    }
    setDone("denied");
    window.location.assign(target);
  };

  const onSwitchTenant = async (tenantId: string | null) => {
    if (!tenantId || tenantId === me.tenant.id || busy) return;
    setSwitching(true);
    setFailure(null);
    try {
      await shellApi.switchTenant(tenantId);
      // Every cached query is tenant scoped: reload this same address, parameters included.
      window.location.reload();
    } catch (error) {
      setSwitching(false);
      setFailure({
        title: t.tenantSwitchFailed,
        body: errorCopy(error).reason,
      });
    }
  };

  if (refused) return <InvalidRequest problem="refused" />;

  return (
    <CenteredCard>
      <div
        data-slot="terraform-authorize-identity"
        className="flex items-center gap-3 border-b border-border-default pb-4"
      >
        <Avatar size="lg" name={name} src={me.avatar_url} paired />
        <div className="min-w-0">
          <p className="m-0 truncate text-body-strong text-fg-default">
            {t.signedInAs(name)}
          </p>
          <p className="m-0 truncate text-small text-fg-muted">
            {me.organization.name}
          </p>
        </div>
      </div>

      <div className="grid gap-2">
        <h1
          ref={heading}
          tabIndex={-1}
          className="m-0 text-page text-fg-default outline-none"
        >
          {t.title}
        </h1>
        <p className="m-0 text-body text-fg-muted">{t.intro}</p>
      </div>

      {tenantList.length > 1 ? (
        <Field>
          <FieldLabel>{t.tenantLabel}</FieldLabel>
          <Select value={me.tenant.id} onValueChange={onSwitchTenant}>
            <SelectTrigger disabled={busy} />
            <SelectContent>
              {tenantList.map((tenant) => (
                <SelectItem key={tenant.id} value={tenant.id}>
                  {tenant.name}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          <FieldDescription>{t.tenantDescription}</FieldDescription>
        </Field>
      ) : null}

      <DescriptionList aria-label={t.detailsLabel}>
        <DescriptionListItem term={t.termApplication}>
          {t.valueApplication}
        </DescriptionListItem>
        {registryHost ? (
          <DescriptionListItem term={t.termRegistry} mono>
            {registryHost}
          </DescriptionListItem>
        ) : null}
        {tenantList.length > 1 ? null : (
          <DescriptionListItem term={t.termTenant}>
            {me.tenant.name}
          </DescriptionListItem>
        )}
        <DescriptionListItem term={t.termRole}>
          <Badge>{me.role}</Badge>
        </DescriptionListItem>
        <DescriptionListItem term={t.termPermissions}>
          {t.permissionsValue(me.permissions.length)}
        </DescriptionListItem>
        <DescriptionListItem term={t.termToken} mono>
          {t.tokenName}
        </DescriptionListItem>
        <DescriptionListItem term={t.termLifetime}>
          {lifetime ? t.lifetimeDays(lifetime.default_days) : t.lifetimePolicy}
        </DescriptionListItem>
        <DescriptionListItem term={t.termCallback}>
          {t.callbackValue(callbackHost)}
        </DescriptionListItem>
      </DescriptionList>
      <p className="m-0 text-small text-fg-muted">{t.afterNote}</p>

      {failure ? (
        <InlineAlert
          ref={failureAlert}
          tone="error"
          insertion="after-action"
          title={failure.title}
        >
          {failure.body}
        </InlineAlert>
      ) : null}

      {done ? (
        <div
          role="status"
          className="flex items-center gap-2 text-body text-fg-muted"
        >
          <Spinner size={20} label={t.returning} />
          <span>
            {done === "approved" ? t.returningApproved : t.returningDenied}
          </span>
        </div>
      ) : (
        <div className="grid gap-2">
          <Button
            variant="primary"
            data-action="authorize"
            loading={authorize.isPending}
            disabled={busy && !authorize.isPending}
            onClick={onAuthorize}
          >
            {t.authorize}
          </Button>
          <Button
            variant="secondary"
            data-action="deny"
            disabled={busy}
            onClick={onDeny}
          >
            {t.deny}
          </Button>
        </div>
      )}
    </CenteredCard>
  );
}
