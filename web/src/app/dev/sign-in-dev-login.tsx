import { usePersonas } from "./personas-api";
import { PersonaList } from "./persona-list";

/**
 * Dev-only block of the sign-in page: sign in as a seeded persona. Rendered only in a dev build (the page
 * lazy-loads this behind import.meta.env.DEV) and only when the server answers the persona endpoints, which
 * exist only in a `-tags devlogin` binary. Anywhere else it renders nothing.
 */
export default function SignInDevLogin({
  onSignedIn,
}: {
  onSignedIn: () => void;
}) {
  const state = usePersonas();
  if (state.status !== "ready") return null;
  return (
    <section
      data-slot="sign-in-dev-login"
      aria-label="Development sign-in"
      className="mt-6 flex flex-col gap-3 border-t border-border-default pt-4"
    >
      <h2 className="m-0 text-section text-fg-default">Development sign-in</h2>
      <PersonaList onSwitched={onSignedIn} />
    </section>
  );
}
