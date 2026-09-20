import { createFileRoute } from "@tanstack/react-router";

import { Billing } from "@/screens/billing";

export const Route = createFileRoute("/_authenticated/billing")({
  component: Billing,
});
