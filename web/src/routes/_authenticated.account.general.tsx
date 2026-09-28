import { createFileRoute } from "@tanstack/react-router";

import { AccountGeneral } from "@/screens/account-general";

export const Route = createFileRoute("/_authenticated/account/general")({
  component: AccountGeneral,
});
