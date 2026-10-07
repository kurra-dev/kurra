import {
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { Trans } from "@lingui/react/macro";

import { Avatar } from "@/components/avatar";
import { Button } from "@/components/button";
import { Checkbox } from "@/components/checkbox";
import {
  DescriptionList,
  DescriptionListItem,
} from "@/components/description-list";
import {
  Field,
  FieldDescription,
  FieldFormScope,
  FieldLabel,
} from "@/components/field";
import { InlineAlert } from "@/components/inline-alert";
import { Spinner } from "@/components/loading-indicator";
import { NumberInput } from "@/components/number-input";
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
import {
  useTerraformAuthorize,
  type TerraformAuthorizeInput,
} from "../../lib/queries/terraform";
import { useLifetimeMessages } from "../account/account.messages";
import {
  lifetimeHelper,
  mayNeverExpire,
  policyFromMe,
  validateDays,
} from "../account/token-lifetime";
import { TOKENS_SELF } from "../account/token-model";
import { RegistryMultiSelect } from "../account/token-registries";
import { useTokenScopeMessages } from "../account/token-scope.messages";
import {
  approvedTarget,
  checkRequest,
  deniedTarget,
  type AuthorizeRequest,
  type RequestProblem,
} from "./request";
import { useTerraformAuthorizeMessages } from "./terraform-authorize.messages";

/** The one permission a Terraform login gives the command line. */
const TERRAFORM_PULL = "terraform:pull";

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
    <Consent request={checked.request} registryHost={checked.registryHost} />
  );
}

function Consent({
  request,
  registryHost,
}: {
  request: AuthorizeRequest;
  registryHost: string | null;
}) {
  const t = useTerraformAuthorizeMessages();
  const lifetimeCopy = useLifetimeMessages();
  const scopeCopy = useTokenScopeMessages();
  const errorCopy = useApiErrorCopy();
  const { me } = useAuth();
  const authorize = useTerraformAuthorize();
  const tenants = useMyTenantsInOrg(me.organization.id);
  useDocumentTitle(t.documentTitle);

  const policy = policyFromMe(me);
  const [days, setDays] = useState<number | null>(policy.defaultDays);
  const [never, setNever] = useState(false);
  const [lifetimeError, setLifetimeError] = useState<string | null>(null);
  const [registryIds, setRegistryIds] = useState<readonly string[]>([]);
  const [registryError, setRegistryError] = useState<string | null>(null);
  const [attempted, setAttempted] = useState(false);
  const lacksPull = !me.permissions.includes(TERRAFORM_PULL);
  // A login mints a personal token, which needs tokens:self.
  const lacksSelf = !me.permissions.includes(TOKENS_SELF);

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

  const onAuthorize = () => {
    if (busy) return;
    setFailure(null);
    setRegistryError(null);
    // From now on the fields show their errors without waiting for a blur.
    setAttempted(true);
    const lifetimeProblem = never
      ? null
      : validateDays(days, policy, lifetimeCopy);
    setLifetimeError(lifetimeProblem);
    if (lifetimeProblem) return;
    const body: TerraformAuthorizeInput = {
      ...request,
      ...(never
        ? { never_expires: true }
        : days === null
          ? {}
          : { expires_in_days: days }),
      // A login for a registry host is limited to that registry by the server; only a console login chooses.
      ...(registryHost === null && registryIds.length > 0
        ? { registry_ids: [...registryIds] }
        : {}),
    };
    authorize.mutate(body, {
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
        if (error instanceof APIError && error.status === 422) {
          // A lifetime or registry the server won't take belongs at its field, not on the "can't be used" page.
          const fields = (error.details ?? []).map((d) => d.field);
          if (
            fields.some((f) => f === "expires_in_days" || f === "never_expires")
          ) {
            setLifetimeError(lifetimeCopy.serverRejected);
            return;
          }
          if (fields.includes("registry_ids")) {
            setRegistryError(t.registryRejected);
            return;
          }
        }
        if (
          error instanceof APIError &&
          (error.status === 400 || error.status === 422)
        ) {
          setRefused(true);
          return;
        }
        if (
          error instanceof APIError &&
          error.code === "permission_escalation"
        ) {
          setFailure({ title: t.noPullTitle, body: t.noPullBody });
          return;
        }
        if (
          lacksSelf &&
          error instanceof APIError &&
          error.status === 403 &&
          error.code === "forbidden"
        ) {
          setFailure({ title: t.noPullTitle, body: t.noSelfNote });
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
        <DescriptionListItem term={t.termAccess}>
          <Trans
            id="terraform-authorize.value-access"
            comment="Says what the token can do: install modules and providers. The code is the permission key and is not translated."
          >
            Install modules and providers, with the{" "}
            <code className="text-mono">{TERRAFORM_PULL}</code> permission
          </Trans>
        </DescriptionListItem>
      </DescriptionList>

      {lacksSelf ? (
        <InlineAlert tone="warning">{t.noSelfNote}</InlineAlert>
      ) : lacksPull ? (
        <InlineAlert tone="warning">{t.noPullNote}</InlineAlert>
      ) : null}

      <FieldFormScope submitted={attempted} busy={authorize.isPending}>
        {registryHost === null ? (
          <Field error={registryError}>
            <FieldLabel>{scopeCopy.registriesLabel}</FieldLabel>
            <RegistryMultiSelect
              tenantId={me.tenant.id}
              value={registryIds}
              onValueChange={(next) => {
                setRegistryError(null);
                setRegistryIds(next);
              }}
            />
            <FieldDescription>{scopeCopy.registriesHelp}</FieldDescription>
          </Field>
        ) : null}

        {never ? null : (
          <Field error={lifetimeError}>
            <FieldLabel>{lifetimeCopy.label}</FieldLabel>
            <NumberInput
              value={days}
              onValueChange={(next) => {
                setLifetimeError(null);
                setDays(next);
              }}
              min={1}
              {...(policy.ceilingDays !== null
                ? { max: policy.ceilingDays }
                : {})}
              unit={lifetimeCopy.unit}
            />
            <FieldDescription>
              {lifetimeHelper(policy, lifetimeCopy)}
            </FieldDescription>
          </Field>
        )}
        {mayNeverExpire(policy) ? (
          <Checkbox
            checked={never}
            onCheckedChange={(next) => {
              setLifetimeError(null);
              setNever(next);
            }}
          >
            {lifetimeCopy.never}
          </Checkbox>
        ) : null}
      </FieldFormScope>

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
