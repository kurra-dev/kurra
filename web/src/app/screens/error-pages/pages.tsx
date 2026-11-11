import { useEffect, useRef, useState } from "react";
import { useLocation } from "@tanstack/react-router";

import { Button } from "@/components/button";
import { CopyControl } from "@/components/copy-control";

import { AppLink } from "../../layout/links";
import { useNavigateToHref } from "../../layout/navigate";
import {
  currentNavId,
  hrefFor,
  labelOf,
  NAV_ITEMS,
  searchHref,
} from "../../layout/nav";
import { useSwitchTenant } from "../../layout/tenant-switch";
import { useMeQuery } from "../../lib/auth";
import { signInUrl } from "../../lib/paths";
import { useMyTenantsInOrg } from "../../lib/queries/shell";
import { ErrorPage, type ErrorPageProps } from "./error-page";
import { useErrorPagesMessages } from "./error-pages.messages";
import { buildReference, newErrorId } from "./status";

type ChromeProp = Pick<ErrorPageProps, "chrome">;

function GoToSearch() {
  const m = useErrorPagesMessages();
  return (
    <Button asChild variant="primary">
      <AppLink href={searchHref}>{m.goToSearch}</AppLink>
    </Button>
  );
}

// Back when there is somewhere to go back to, else Search (a page opened in a new tab has no history).
function GoBack() {
  const m = useErrorPagesMessages();
  const navigate = useNavigateToHref();
  return (
    <Button
      variant="secondary"
      onClick={() => {
        if (window.history.length > 1) window.history.back();
        else navigate(searchHref);
      }}
    >
      {m.goBack}
    </Button>
  );
}

/** 404: nothing matches the address. */
export function NotFoundPage({ chrome }: ChromeProp) {
  const m = useErrorPagesMessages();
  return (
    <ErrorPage
      chrome={chrome}
      status={404}
      documentTitle={m.notFoundDocumentTitle}
      title={m.notFoundTitle}
      description={m.notFoundBody}
      actions={
        <>
          <GoToSearch />
          <GoBack />
        </>
      }
    />
  );
}

/** 401: no session. The primary action is a real link to sign-in that returns to the current address. */
export function UnauthorizedPage({ chrome }: ChromeProp) {
  const m = useErrorPagesMessages();
  const href = signInUrl(window.location.pathname + window.location.search);
  return (
    <ErrorPage
      chrome={chrome}
      status={401}
      documentTitle={m.unauthorizedDocumentTitle}
      title={m.unauthorizedTitle}
      description={m.unauthorizedBody}
      actions={
        <Button asChild variant="primary">
          <a href={href}>{m.signIn}</a>
        </Button>
      }
    />
  );
}

/**
 * 403: signed in, not allowed. `navId` (a NAV_ITEMS id) names the area; `permission` is shown only when the caller
 * has one to pass on to an administrator.
 */
export function ForbiddenPage({
  chrome,
  navId,
  permission,
}: ChromeProp & { navId?: string; permission?: string }) {
  const m = useErrorPagesMessages();
  const item = navId ? NAV_ITEMS.find((i) => i.id === navId) : undefined;
  return (
    <ErrorPage
      chrome={chrome}
      status={403}
      documentTitle={m.forbiddenDocumentTitle}
      title={m.forbiddenTitle}
      description={
        item ? m.forbiddenBodyArea(labelOf(item.label)) : m.forbiddenBody
      }
      actions={
        <>
          <GoToSearch />
          <GoBack />
        </>
      }
    >
      {permission ? (
        <p className="m-0 text-small text-fg-muted">
          <code className="text-mono-small">
            {m.forbiddenPermission(permission)}
          </code>
        </p>
      ) : null}
    </ErrorPage>
  );
}

/**
 * A tenant page opened by a session with no tenant (an organization role only). Points to the organization's settings,
 * and offers to switch into any tenant the person was given since signing in.
 */
export function NoTenantPage({ chrome }: ChromeProp) {
  const m = useErrorPagesMessages();
  const me = useMeQuery().data;
  const settings = NAV_ITEMS.find((i) => i.id === "organization.settings");
  return (
    <ErrorPage
      chrome={chrome}
      status={403}
      caption={me?.organization.name}
      documentTitle={m.noTenantDocumentTitle}
      title={m.noTenantTitle}
      description={m.noTenantBody}
      actions={
        settings ? (
          <Button asChild variant="primary">
            <AppLink href={hrefFor(settings)}>
              {m.goToOrganizationSettings}
            </AppLink>
          </Button>
        ) : (
          <GoBack />
        )
      }
    >
      {me ? <TenantChoices orgId={me.organization.id} /> : null}
    </ErrorPage>
  );
}

// The caller's own tenants, as switch buttons; nothing while loading, on failure or when there are none.
function TenantChoices({ orgId }: { orgId: string }) {
  const m = useErrorPagesMessages();
  const tenants = useMyTenantsInOrg(orgId);
  const pathname = useLocation({ select: (l) => l.pathname });
  const switchTenant = useSwitchTenant(currentNavId(pathname));
  const list = tenants.data ?? [];
  if (list.length === 0) return null;
  return (
    <div data-slot="no-tenant-choices" className="grid gap-2">
      <p className="m-0 text-body text-fg-default">{m.noTenantSwitchIntro}</p>
      <div className="flex flex-wrap gap-2">
        {list.map((tenant) => (
          <Button
            key={tenant.id}
            variant="secondary"
            onClick={() => void switchTenant(tenant.id)}
          >
            {m.switchToTenant(tenant.name)}
          </Button>
        ))}
      </div>
    </div>
  );
}

/**
 * 500: an unexpected error. The real error goes to the console; the page shows only a short reference (id, time,
 * path without query) that is safe to share.
 */
export function ServerErrorPage({
  chrome,
  error,
}: ChromeProp & { error?: unknown }) {
  const m = useErrorPagesMessages();
  const [reference] = useState(() =>
    buildReference(newErrorId(), new Date(), window.location.pathname),
  );
  const valueRef = useRef<HTMLElement>(null);
  useEffect(() => {
    if (error !== undefined) console.error(`[kurra] ${reference}`, error);
  }, [error, reference]);
  return (
    <ErrorPage
      chrome={chrome}
      status={500}
      documentTitle={m.serverErrorDocumentTitle}
      title={m.serverErrorTitle}
      description={m.serverErrorBody}
      actions={
        <>
          <Button variant="primary" onClick={() => window.location.reload()}>
            {m.reloadPage}
          </Button>
          <GoBack />
        </>
      }
    >
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
        <span className="text-small text-fg-muted">{m.referenceLabel}</span>
        <code
          ref={valueRef}
          className="break-all text-mono-small text-fg-default"
        >
          {reference}
        </code>
        <CopyControl
          variant="inline"
          value={reference}
          noun={m.referenceNoun}
          valueRef={valueRef}
        />
      </div>
    </ErrorPage>
  );
}

/** 503 (also 502 and 504, or no answer at all): the server can't be reached. `onRetry` defaults to a reload. */
export function UnavailablePage({
  chrome,
  onRetry,
}: ChromeProp & { onRetry?: () => void }) {
  const m = useErrorPagesMessages();
  return (
    <ErrorPage
      chrome={chrome}
      status={503}
      documentTitle={m.unavailableDocumentTitle}
      title={m.unavailableTitle}
      description={m.unavailableBody}
      actions={
        <Button
          variant="primary"
          onClick={onRetry ?? (() => window.location.reload())}
        >
          {m.tryAgain}
        </Button>
      }
    >
      <p className="m-0 text-small text-fg-muted">{m.unavailableNote}</p>
    </ErrorPage>
  );
}
