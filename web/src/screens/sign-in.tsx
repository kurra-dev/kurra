// Placeholder sign-in screen — proves the routing/build architecture per
// the frontend plan §9. The real flow is blocked on
// the session auth design landing server-side; this is not that flow.
export function SignIn() {
  return (
    <main className="flex min-h-screen items-center justify-center bg-bg px-4">
      <div className="w-full max-w-sm rounded-[var(--radius)] border border-border bg-surface p-8 shadow-sm">
        <div className="mb-6 font-mono text-lg font-semibold tracking-tight text-text">
          kurra
        </div>
        <p className="mb-6 text-sm text-text-muted">
          Sign-in is not wired up yet — this screen exists to prove the
          app shell builds and routes correctly.
        </p>
        <button
          type="button"
          disabled
          className="w-full rounded-[var(--radius)] bg-primary px-4 py-2 text-sm font-medium text-primary-foreground opacity-50"
        >
          Continue with GitHub
        </button>
      </div>
    </main>
  );
}
