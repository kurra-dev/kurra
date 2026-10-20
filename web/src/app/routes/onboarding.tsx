import { useEffect } from "react";
import { createFileRoute } from "@tanstack/react-router";

import { useFragmentToken } from "../lib/fragment-token";
import { Onboarding } from "../screens/onboarding";

// /dashboard/onboarding#token=... Where the GitHub sign-in sends a browser that has no session yet. Outside
// the `_authenticated` layout on purpose: there is nothing to guard and no app frame to show. The signed token in
// the address fragment is this page's only authority; it is read into memory and the fragment is removed from the
// address and the history entry.
export const Route = createFileRoute("/onboarding")({
  component: RouteComponent,
});

function RouteComponent() {
  const { token, strip } = useFragmentToken();
  useEffect(() => {
    if (token !== "") strip();
  }, [token, strip]);
  return <Onboarding token={token} />;
}
