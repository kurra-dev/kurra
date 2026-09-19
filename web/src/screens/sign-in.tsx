import { Button } from "@/components/ui/button";

interface SignInProps {
  // next is an app-relative path to return to after a successful login —
  // e.g. routes/index.tsx forwarding internal/api/terraform_oauth.go's
  // ?next= bounce (see terraformWebSignInRedirect) so `terraform login`'s
  // browser step lands back on the CLI authorization confirm page
  // instead of the dashboard. Forwarded to GitHub's login route
  // unchanged; validated server-side there and again at the callback
  // (isSafeRedirectPath), not just trusted here.
  next?: string;
}

// The 9 ecosystems kurra actually mirrors — 8 from the credential
// ecosystem enum (internal/api/admin.go's validation error) plus
// terraform, which has its own provider-mirror protocol rather than a
// generic credential record. Matches PackageDetail's own per-ecosystem
// examples (package-detail/*-section.tsx).
const ECOSYSTEMS = [
  "npm",
  "pypi",
  "go",
  "cargo",
  "maven",
  "nuget",
  "docker",
  "helm",
  "terraform",
];

// Real sign-in — full navigations (not fetches) into the backend's own
// OAuth redirect flow. GitHub is the only path shown: there's no way to
// know pre-auth whether an org has SSO configured (the functional design
// §3.5 — "SSO appears only when your org has a connection configured,"
// left generic here since kurra doesn't expose that check yet).
export function SignIn({ next }: SignInProps) {
  const loginURL = next
    ? `/oauth/github/login?next=${encodeURIComponent(next)}`
    : "/oauth/github/login";

  return (
    <main className="flex min-h-screen">
      <div className="hidden w-3/5 shrink-0 flex-col justify-between bg-primary p-14 text-primary-foreground lg:flex">
        <div>
          <div className="flex items-center gap-3">
            <span className="flex h-[34px] w-[34px] shrink-0 items-center justify-center rounded-[9px] bg-primary-foreground text-primary">
              <svg
                width="15"
                height="15"
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                strokeWidth="2.4"
                strokeLinecap="round"
                strokeLinejoin="round"
                aria-hidden="true"
              >
                <path d="m21 16-9 5-9-5" />
                <path d="m3 7 9 5 9-5" />
                <path d="M12 22V12" />
                <path d="m21 7-9-5-9 5" />
              </svg>
            </span>
            <span className="font-mono text-base font-bold tracking-wide">
              KURRA
            </span>
          </div>
          <div className="mt-[88px] max-w-[460px]">
            <p className="text-[15px] leading-[1.75] text-primary-foreground/75">
              A caching gateway for the package registries your builds
              already depend on — cached, scanned, and policy-checked
              before anything reaches a build.
            </p>
            <div className="mt-[22px] flex flex-wrap gap-[7px]">
              {ECOSYSTEMS.map((eco) => (
                <span
                  key={eco}
                  className="rounded-full border border-primary-foreground/[.16] px-[11px] py-1 font-mono text-[11px] text-primary-foreground/55"
                >
                  {eco}
                </span>
              ))}
            </div>
          </div>
        </div>
        <div className="text-[11px] text-primary-foreground/40">
          kurra.dev
        </div>
      </div>

      <div className="flex flex-1 items-center justify-center bg-surface px-4">
        <div className="w-full max-w-[340px]">
          <h1 className="mb-1.5 text-[19px] font-bold tracking-tight text-text">
            Sign in to kurra
          </h1>
          <p className="mb-7 text-[12.5px] text-text-muted">
            Access your organization&apos;s caching gateway.
          </p>
          <Button
            className="w-full"
            onClick={() => {
              window.location.href = loginURL;
            }}
          >
            <GitHubMark />
            Continue with GitHub
          </Button>
          <p className="mt-[18px] text-[11px] leading-[1.55] text-text-muted">
            GitHub OAuth only — there&apos;s no email/password form, and no
            SSO option is shown here, since kurra can&apos;t yet tell which
            org you belong to before you authenticate. If your org has
            SAML/OIDC configured, GitHub sign-in still gets you in; your
            org&apos;s identity provider isn&apos;t in this loop today.
          </p>
          <p className="mt-[22px] text-[11px] leading-[1.55] text-text-muted">
            First time? Signing in with GitHub creates your account. No org
            membership yet → Onboarding; member of one org → straight into
            it; member of more than one → Select organization.
          </p>
        </div>
      </div>
    </main>
  );
}

function GitHubMark() {
  return (
    <svg
      width="16"
      height="16"
      viewBox="0 0 16 16"
      fill="currentColor"
      aria-hidden="true"
    >
      <path d="M8 0C3.58 0 0 3.58 0 8c0 3.54 2.29 6.53 5.47 7.59.4.07.55-.17.55-.38 0-.19-.01-.82-.01-1.49-2.01.37-2.53-.49-2.69-.94-.09-.23-.48-.94-.82-1.13-.28-.15-.68-.52-.01-.53.63-.01 1.08.58 1.23.82.72 1.21 1.87.87 2.33.66.07-.52.28-.87.51-1.07-1.78-.2-3.64-.89-3.64-3.95 0-.87.31-1.59.82-2.15-.08-.2-.36-1.02.08-2.12 0 0 .67-.21 2.2.82.64-.18 1.32-.27 2-.27.68 0 1.36.09 2 .27 1.53-1.04 2.2-.82 2.2-.82.44 1.1.16 1.92.08 2.12.51.56.82 1.27.82 2.15 0 3.07-1.87 3.75-3.65 3.95.29.25.54.73.54 1.48 0 1.07-.01 1.93-.01 2.2 0 .21.15.46.55.38A8.01 8.01 0 0 0 16 8c0-4.42-3.58-8-8-8Z" />
    </svg>
  );
}
