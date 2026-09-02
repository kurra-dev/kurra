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
    <main className="flex min-h-screen items-center justify-center bg-bg px-4">
      <div className="w-full max-w-sm rounded-[var(--radius)] border border-border bg-surface p-8 shadow-sm">
        <div className="mb-6 font-mono text-lg font-semibold tracking-tight text-text">
          Kurra
        </div>
        <p className="mb-6 text-sm text-text-muted">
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
