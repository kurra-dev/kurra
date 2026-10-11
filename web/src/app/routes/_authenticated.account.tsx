import { createFileRoute } from "@tanstack/react-router";

import {
  Account,
  prefetchAccount,
  validateAccountSearch,
} from "../screens/account";
import { useNavigationBlocker } from "../lib/use-navigation-blocker";

// The signed-in person's own page. No permission gate: every route it calls is self service (me_self_service.go).
// `form=token` shows the create token page in place of the sections.
export const Route = createFileRoute("/_authenticated/account")({
  validateSearch: validateAccountSearch,
  loaderDeps: ({ search: { form } }) => ({ form }),
  loader: ({ context, deps }) =>
    prefetchAccount(context.queryClient, context.me, deps),
  component: RouteComponent,
});

// A thin wrapper handing plain props to Account. Opening the form pushes a history entry (Back closes it); closing it
// replaces the entry. Closing from the form's own Cancel or after creating must not ask about unsaved changes again.
function RouteComponent() {
  const search = Route.useSearch();
  const navigate = Route.useNavigate();
  const { navigationBlocker, closing } = useNavigationBlocker();
  return (
    <Account
      search={search}
      navigationBlocker={navigationBlocker}
      onSearchChange={(patch, options) => {
        const go = () =>
          navigate({
            search: patch.form ? { form: patch.form } : {},
            replace: options?.replace,
          });
        void (patch.form === undefined ? closing(go) : go());
      }}
    />
  );
}
