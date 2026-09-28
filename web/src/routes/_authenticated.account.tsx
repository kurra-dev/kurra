import { createFileRoute } from "@tanstack/react-router";

import { AccountLayout } from "@/screens/account-layout";

// Layout route for /account and its children (general, activity) —
// see screens/account-layout.tsx's own doc.
export const Route = createFileRoute("/_authenticated/account")({
  component: AccountLayout,
});
