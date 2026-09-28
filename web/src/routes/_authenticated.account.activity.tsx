import { createFileRoute } from "@tanstack/react-router";

import { AccountActivity } from "@/screens/account-activity";

export const Route = createFileRoute("/_authenticated/account/activity")({
  component: AccountActivity,
});
