import { useEffect, useRef, useState } from "react";

import { Button } from "@/components/button";
import { CopyControl } from "@/components/copy-control";

import { AppLink } from "../../layout/links";
import { useNavigateToHref } from "../../layout/navigate";
import { labelOf, NAV_ITEMS, searchHref } from "../../layout/nav";
import { APP_BASE, SIGN_IN_PATH, signInUrl } from "../../lib/paths";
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

// The sign-in callback sends a person who belongs to several organizations here with a signed `token`, but this
// console has no page for choosing one yet. Say so, rather than calling it a wrong address.
const SELECT_ORGANIZATION_PATH = `${APP_BASE}/select-organization`;

function isSelectOrganization(): boolean {
  return (
    window.location.pathname.replace(/\/+$/, "") === SELECT_ORGANIZATION_PATH
  );
}

/** 404: nothing matches the address. */
export function NotFoundPage({ chrome }: ChromeProp) {
  const m = useErrorPagesMessages();
  if (isSelectOrganization()) {
    return (
      <ErrorPage
        chrome={chrome}
        status={404}
        documentTitle={m.selectOrganizationDocumentTitle}
        title={m.selectOrganizationTitle}
        description={m.selectOrganizationBody}
        actions={
          <Button asChild variant="primary">
            <a href={SIGN_IN_PATH}>{m.signIn}</a>
          </Button>
        }
      />
    );
  }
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
