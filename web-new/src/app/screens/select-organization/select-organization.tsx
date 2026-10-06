import {
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type ReactNode,
} from "react";

import { Avatar } from "@/components/avatar";
import { initialsOf } from "@/components/avatar/avatar.initials";
import { Button } from "@/components/button";
import { Icon } from "@/components/icon";
import { InlineAlert } from "@/components/inline-alert";
import { Spinner } from "@/components/loading-indicator";

import { APIError } from "../../lib/api";
import { useApiErrorCopy } from "../../lib/api-error-copy";
import { APP_BASE, SIGN_IN_PATH } from "../../lib/paths";
import {
  useChooseOrganization,
  useNewOrganization,
  useSelectOrganizationInfo,
  type OrganizationChoice,
  type SelectOrganizationInfo,
} from "../../lib/queries/select-organization";
import { useSelectOrganizationMessages } from "./select-organization.messages";

/** Full navigation: the session cookie was just set, so the app has to load from scratch. */
function enterApp() {
  window.location.assign(`${APP_BASE}/`);
}

function leaveToSignIn() {
  window.location.assign(SIGN_IN_PATH);
}

/** The onboarding page takes the fresh token the server minted; it is encoded, never spliced in raw. */
function goToOnboarding(onboardingToken: string) {
  window.location.assign(
    `${APP_BASE}/onboarding?token=${encodeURIComponent(onboardingToken)}`,
  );
}

function CenteredCard({ children }: { children: ReactNode }) {
  return (
    <main
      data-slot="select-organization"
      className="flex min-h-screen items-center justify-center bg-bg-canvas p-6"
    >
      <div className="flex w-full max-w-form flex-col gap-5 rounded-panel border border-border-default bg-bg-surface p-6">
        {children}
      </div>
    </main>
  );
}

/** The one h1, which takes focus when the state it belongs to appears. */
function PageHeading({ children }: { children: ReactNode }) {
  const ref = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    ref.current?.focus();
  }, []);
  return (
    <h1
      ref={ref}
      tabIndex={-1}
      className="m-0 text-page text-fg-default outline-none"
    >
      {children}
    </h1>
  );
}

/** A dead end with one way out: the sign-in page. */
function DeadEnd({ title, body }: { title: string; body: string }) {
  const t = useSelectOrganizationMessages();
  return (
    <CenteredCard>
      <div className="grid gap-2">
        <PageHeading>{title}</PageHeading>
        <p className="m-0 text-body text-fg-muted">{body}</p>
      </div>
      <div>
        <Button variant="primary" onClick={leaveToSignIn}>
          {t.signInAgain}
        </Button>
      </div>
    </CenteredCard>
  );
}

/** A 422 means the token itself was refused (used, invalid or expired). */
function tokenRefused(error: unknown): boolean {
  return error instanceof APIError && error.status === 422;
}

/**
 * Where the GitHub sign-in sends a person who belongs to several organizations. The signed token in the address is
 * the only authority here. It is read once into memory and `onTokenRead` removes it from the address bar, so it is
 * never left in the URL, the history entry or a referrer; after that a reload shows the unusable-link state, which
 * is the intended trade. See ./README.md.
 */
export function SelectOrganization({
  token,
  onTokenRead,
}: {
  token: string;
  onTokenRead?: () => void;
}) {
  const t = useSelectOrganizationMessages();
  // The first non-empty token wins and stays; the address no longer carries it after `onTokenRead`.
  const held = useRef("");
  if (token !== "" && held.current === "") held.current = token;
  const heldToken = held.current;

  const stripped = useRef(false);
  useEffect(() => {
    if (heldToken === "" || stripped.current) return;
    stripped.current = true;
    onTokenRead?.();
  }, [heldToken, onTokenRead]);

  const info = useSelectOrganizationInfo(heldToken);

  useLayoutEffect(() => {
    const previous = document.title;
    document.title = t.documentTitle;
    return () => {
      document.title = previous;
    };
  }, [t.documentTitle]);

  if (heldToken === "" || (info.isError && isRefused(info.error))) {
    return <DeadEnd title={t.invalidTitle} body={t.invalidBody} />;
  }
  if (info.isError) {
    return <LoadFailed error={info.error} onRetry={() => info.refetch()} />;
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
  return <Chooser token={heldToken} info={info.data} />;
}

/** The lookup answers 400 for a token that is missing, malformed or expired. */
function isRefused(error: unknown): boolean {
  return (
    error instanceof APIError && (error.status === 400 || error.status === 422)
  );
}

function LoadFailed({
  error,
  onRetry,
}: {
  error: unknown;
  onRetry: () => void;
}) {
  const t = useSelectOrganizationMessages();
  const errorCopy = useApiErrorCopy();
  return (
    <CenteredCard>
      <PageHeading>{t.title}</PageHeading>
      <InlineAlert tone="error" insertion="static" title={t.loadFailedTitle}>
        {errorCopy(error).reason}
      </InlineAlert>
      <div className="flex flex-wrap gap-3">
        <Button variant="primary" onClick={onRetry}>
          {t.tryAgain}
        </Button>
        <Button variant="secondary" onClick={leaveToSignIn}>
          {t.signInAgain}
        </Button>
      </div>
    </CenteredCard>
  );
}

const ROW =
  "focus-ring flex min-h-11 w-full cursor-pointer items-center gap-3 rounded-control border border-border-default bg-bg-surface p-3 text-left text-fg-default hover:bg-bg-inset aria-disabled:cursor-default aria-disabled:opacity-60 aria-disabled:hover:bg-bg-surface";

function Chooser({
  token,
  info,
}: {
  token: string;
  info: SelectOrganizationInfo;
}) {
  const t = useSelectOrganizationMessages();
  const errorCopy = useApiErrorCopy();
  const choose = useChooseOrganization();
  const create = useNewOrganization();

  const [pendingId, setPendingId] = useState<string | null>(null);
  const [refused, setRefused] = useState<"expired" | "gone" | null>(null);
  // Set once a call succeeds and kept: the page is leaving, so no control comes back.
  const [leaving, setLeaving] = useState(false);
  const [chooseError, setChooseError] = useState<string | null>(null);
  const [createError, setCreateError] = useState<string | null>(null);

  const busy = choose.isPending || create.isPending || leaving;

  if (refused === "expired") {
    return <DeadEnd title={t.expiredTitle} body={t.expiredBody} />;
  }
  if (refused === "gone") {
    return <DeadEnd title={t.goneTitle} body={t.goneBody} />;
  }

  // The server sends no meaningful order, so list by name.
  const organizations = [...info.organizations].sort((a, b) =>
    a.name.localeCompare(b.name),
  );

  const onChoose = (org: OrganizationChoice) => {
    if (busy) return;
    setChooseError(null);
    setCreateError(null);
    setPendingId(org.id);
    choose.mutate(
      { token, organization_id: org.id },
      {
        onSuccess: () => {
          setLeaving(true);
          enterApp();
        },
        onError: (error) => {
          setPendingId(null);
          // The token is spent before membership is checked, so a 404 ends this sign-in too.
          if (tokenRefused(error)) setRefused("expired");
          else if (error instanceof APIError && error.status === 404)
            setRefused("gone");
          else setChooseError(errorCopy(error).reason);
        },
      },
    );
  };

  const onCreate = () => {
    if (busy) return;
    setChooseError(null);
    setCreateError(null);
    create.mutate(token, {
      onSuccess: (answer) => {
        if (
          typeof answer.onboarding_token !== "string" ||
          answer.onboarding_token === ""
        ) {
          // The token was spent and nothing usable came back: only a new sign-in can continue.
          setRefused("expired");
          return;
        }
        setLeaving(true);
        goToOnboarding(answer.onboarding_token);
      },
      onError: (error) => {
        if (tokenRefused(error)) setRefused("expired");
        else setCreateError(errorCopy(error).reason);
      },
    });
  };

  return (
    <CenteredCard>
      <div
        data-slot="select-organization-identity"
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
            {t.memberOf(info.organizations.length)}
          </p>
        </div>
      </div>

      <div className="grid gap-2">
        <PageHeading>{t.title}</PageHeading>
        <p className="m-0 text-body text-fg-muted">
          {organizations.length > 0 ? t.description : t.noOrganizations}
        </p>
      </div>

      {organizations.length > 0 ? (
        <ul
          aria-label={t.listLabel}
          className="m-0 grid list-none gap-2 p-0"
          data-slot="select-organization-list"
        >
          {organizations.map((org) => {
            const picked = pendingId === org.id;
            const tenants = t.tenantCount(org.tenant_count);
            return (
              <li key={org.id}>
                <button
                  type="button"
                  data-action="choose-organization"
                  aria-disabled={busy && !picked ? true : undefined}
                  aria-busy={picked ? true : undefined}
                  className={ROW}
                  onClick={() => onChoose(org)}
                >
                  <span
                    aria-hidden="true"
                    className="inline-grid size-8 shrink-0 place-items-center rounded-control border border-border-default bg-bg-subtle text-small text-fg-default"
                  >
                    {initialsOf(org.name)}
                  </span>
                  <span className="min-w-0 flex-1">
                    <span className="block truncate text-body-strong">
                      {org.name}
                    </span>
                    <span className="block text-small text-fg-muted">
                      {org.role ? t.rowDescription(org.role, tenants) : tenants}
                    </span>
                  </span>
                  {picked ? (
                    <Spinner
                      size={16}
                      label={t.openingOrganization(org.name)}
                    />
                  ) : (
                    <Icon
                      name="chevron-right"
                      size={16}
                      className="shrink-0 text-fg-muted"
                    />
                  )}
                </button>
              </li>
            );
          })}
        </ul>
      ) : null}

      {chooseError ? (
        <InlineAlert
          tone="error"
          insertion="dynamic"
          title={t.chooseFailedTitle}
        >
          {chooseError}
        </InlineAlert>
      ) : null}
      {createError ? (
        <InlineAlert
          tone="error"
          insertion="dynamic"
          title={t.createFailedTitle}
        >
          {createError}
        </InlineAlert>
      ) : null}

      <div>
        <Button
          variant={organizations.length > 0 ? "secondary" : "primary"}
          data-action="create-organization"
          loading={create.isPending}
          disabled={busy && !create.isPending}
          onClick={onCreate}
        >
          {t.createNew}
        </Button>
      </div>
    </CenteredCard>
  );
}
