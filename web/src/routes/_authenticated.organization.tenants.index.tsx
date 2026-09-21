import { createFileRoute } from "@tanstack/react-router";

import { Tenants } from "@/screens/tenants";

export const Route = createFileRoute("/_authenticated/organization/tenants/")({
  component: Tenants,
});
