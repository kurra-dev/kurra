import { createFileRoute } from "@tanstack/react-router";

import { useFragmentToken } from "../lib/fragment-token";
import { SelectOrganization } from "../screens/select-organization";

// /dashboard/select-organization#token=... Where the GitHub sign-in sends a person who belongs to several
// organizations. Outside the `_authenticated` layout on purpose: no session exists yet, so there is nothing to guard
// and no app frame to show. The signed token in the address fragment is this page's only authority; the page keeps it
// in memory and this route replaces the history entry with the same address minus the fragment.
export const Route = createFileRoute("/select-organization")({
  component: RouteComponent,
});

function RouteComponent() {
  const { token, strip } = useFragmentToken();
  return <SelectOrganization token={token} onTokenRead={strip} />;
}
