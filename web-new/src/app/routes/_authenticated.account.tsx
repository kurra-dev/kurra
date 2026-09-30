import { createFileRoute } from "@tanstack/react-router";

import { Account } from "../screens/account";

// The signed-in person's own page. No permission gate: every route it calls is self service (me_self_service.go).
export const Route = createFileRoute("/_authenticated/account")({
  component: Account,
});
