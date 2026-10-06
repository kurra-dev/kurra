import { createFileRoute } from "@tanstack/react-router";

import { leaveSignInIfSignedIn } from "../lib/guards";
import { consoleNextPath } from "../lib/next-path";
import { SignIn } from "../screens/sign-in";

// /dashboard-new/sign-in?next=<path>&error=<code>. Where every signed-out visit lands, and where a failed GitHub
// callback returns. Outside the `_authenticated` layout on purpose: no session to guard and no app frame. `next`
// is validated here (a console path only) so the page and the guard only ever see a safe value; `error` is passed
// on as a string and the page maps known codes to its own copy.
export const Route = createFileRoute("/sign-in")({
  validateSearch: (search: Record<string, unknown>) => ({
    next: consoleNextPath(search["next"]),
    error: typeof search["error"] === "string" ? search["error"] : undefined,
  }),
  beforeLoad: ({ context, search }) =>
    leaveSignInIfSignedIn(context.queryClient, search.next),
  component: RouteComponent,
});

function RouteComponent() {
  const { next, error } = Route.useSearch();
  return <SignIn next={next} error={error} />;
}
