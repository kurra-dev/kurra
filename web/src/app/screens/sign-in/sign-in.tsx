import { lazy, Suspense, useEffect, useRef } from "react";

import { Button } from "@/components/button";
import { EcosystemTile, type Ecosystem } from "@/components/ecosystem-tile";
import { InlineAlert } from "@/components/inline-alert";
import { Spinner } from "@/components/loading-indicator";

import { APP_BASE } from "../../lib/paths";
import { useDocumentTitle } from "../../lib/use-document-title";
import { BareHeader } from "../error-pages";
import { githubLoginHref, ssoLoginHref, useSignInProviders } from "./providers";
import { useSignInMessages } from "./sign-in.messages";

// Present only in a dev build: the bundler drops the import (and the dev folder with it) from production.
const DevSignInLogin = import.meta.env.DEV
  ? lazy(() => import("../../dev/sign-in-dev-login"))
  : null;

// The registries kurra fronts: every ecosystem the console knows.
const SIGN_IN_ECOSYSTEMS: readonly Ecosystem[] = [
  "apk",
  "apt",
  "cargo",
  "composer",
  "oci",
  "go",
  "helm",
  "homebrew",
  "maven",
  "npm",
  "nuget",
  "pypi",
  "rpm",
  "rubygems",
  "terraform",
];

function GitHubMark() {
  return (
    <svg
      width="16"
      height="16"
      viewBox="0 0 16 16"
      fill="currentColor"
      aria-hidden="true"
      focusable="false"
    >
      <path d="M8 0C3.58 0 0 3.58 0 8c0 3.54 2.29 6.53 5.47 7.59.4.07.55-.17.55-.38 0-.19-.01-.82-.01-1.49-2.01.37-2.53-.49-2.69-.94-.09-.23-.48-.94-.82-1.13-.28-.15-.68-.52-.01-.53.63-.01 1.08.58 1.23.82.72 1.21 1.87.87 2.33.66.07-.52.28-.87.51-1.07-1.78-.2-3.64-.89-3.64-3.95 0-.87.31-1.59.82-2.15-.08-.2-.36-1.02.08-2.12 0 0 .67-.21 2.2.82.64-.18 1.32-.27 2-.27.68 0 1.36.09 2 .27 1.53-1.04 2.2-.82 2.2-.82.44 1.1.16 1.92.08 2.12.51.56.82 1.27.82 2.15 0 3.07-1.87 3.75-3.65 3.95.29.25.54.73.54 1.48 0 1.07-.01 1.93-.01 2.2 0 .21.15.46.55.38A8.01 8.01 0 0 0 16 8c0-4.42-3.58-8-8-8Z" />
    </svg>
  );
}

/**
 * Where a signed-out person starts: a brand region (logo, tagline, ecosystems) beside the sign-in region
 * (heading, one primary button that continues with single sign-on or GitHub, notes). Below the large breakpoint the brand
 * region folds away and the logo sits above the sign-in region. `next` is already validated by the route; `error` is the
 * failure code the sign-in callback put in the address, shown as fixed copy and never as the raw value. See
 * ./README.md.
 */
export function SignIn({ next, error }: { next?: string; error?: string }) {
  const t = useSignInMessages();
  const providers = useSignInProviders();
  const headingRef = useRef<HTMLHeadingElement>(null);

  // Before the page's own content paints.
  useDocumentTitle(t.documentTitle);
  useEffect(() => {
    headingRef.current?.focus();
  }, []);

  const failure = error ? t.error(error) : undefined;

  return (
    <div data-slot="sign-in" className="flex min-h-screen bg-bg-canvas">
      <aside
        data-slot="sign-in-brand"
        aria-label={t.brandRegionLabel}
        className="hidden w-3/5 shrink-0 flex-col justify-between bg-bg-subtle p-14 min-[1024px]:flex"
      >
        <div>
          <BareHeader className="p-0" />
          <div className="mt-22 flex max-w-[460px] flex-col gap-5">
            <p className="m-0 text-sub text-fg-muted">{t.tagline}</p>
            <ul
              aria-label={t.ecosystemsLabel}
              className="m-0 flex list-none flex-wrap gap-2 p-0"
            >
              {SIGN_IN_ECOSYSTEMS.map((ecosystem) => (
                <li key={ecosystem}>
                  <EcosystemTile ecosystem={ecosystem} size="sm" />
                </li>
              ))}
            </ul>
          </div>
        </div>
        <footer className="text-small text-fg-subtle">{t.footer}</footer>
      </aside>

      <div className="flex min-w-0 flex-1 flex-col">
        <BareHeader className="min-[1024px]:hidden" />
        <main className="flex flex-1 items-center justify-center px-4 pb-16 pt-6 min-[1024px]:py-0">
          <div className="flex w-full max-w-[340px] flex-col gap-3">
            <h1
              ref={headingRef}
              tabIndex={-1}
              className="m-0 text-page text-fg-default outline-none"
            >
              {t.title}
            </h1>
            <p className="m-0 text-body text-fg-muted">{t.intro}</p>

            {failure ? (
              <InlineAlert
                tone="error"
                insertion="after-action"
                title={failure.title}
              >
                {failure.body}
              </InlineAlert>
            ) : null}

            {providers.isPending ? (
              <div className="flex items-center gap-2 py-2 text-body text-fg-muted">
                <Spinner size={20} label={t.loading} />
              </div>
            ) : providers.isError ? (
              <InlineAlert
                tone="error"
                insertion="after-action"
                title={t.loadFailedTitle}
                action={{
                  label: t.tryAgain,
                  loading: providers.isFetching,
                  onClick: () => void providers.refetch(),
                }}
              >
                {t.loadFailedBody}
              </InlineAlert>
            ) : providers.data.sso ? (
              <>
                <div className="mt-2 grid gap-2">
                  <Button asChild variant="primary" className="w-full">
                    <a href={ssoLoginHref(providers.data.sso)}>
                      {providers.data.sso.name
                        ? t.continueWithSso(providers.data.sso.name)
                        : t.continueWithSsoFallback}
                    </a>
                  </Button>
                  {providers.data.github ? (
                    <Button asChild variant="secondary" className="w-full">
                      <a href={githubLoginHref(next)}>
                        <GitHubMark />
                        {t.continueWithGithub}
                      </a>
                    </Button>
                  ) : null}
                </div>
                <p className="m-0 mt-2 text-small text-fg-muted">{t.ssoNote}</p>
              </>
            ) : providers.data.github ? (
              <>
                <div className="mt-2">
                  <Button asChild variant="primary" className="w-full">
                    <a href={githubLoginHref(next)}>
                      <GitHubMark />
                      {t.continueWithGithub}
                    </a>
                  </Button>
                </div>
                <p className="m-0 mt-2 text-small text-fg-muted">
                  {t.githubOnlyNote}
                </p>
                <p className="m-0 text-small text-fg-muted">
                  {t.firstTimeNote}
                </p>
              </>
            ) : (
              <InlineAlert
                tone="warning"
                insertion="static"
                title={t.notConfiguredTitle}
              >
                {t.notConfiguredBody}
              </InlineAlert>
            )}

            {DevSignInLogin ? (
              <Suspense fallback={null}>
                <DevSignInLogin
                  onSignedIn={() =>
                    window.location.assign(next ?? `${APP_BASE}/`)
                  }
                />
              </Suspense>
            ) : null}
          </div>
        </main>
      </div>
    </div>
  );
}
