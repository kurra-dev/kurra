import { createFileRoute } from "@tanstack/react-router";

import { Org } from "@/screens/org";

export const Route = createFileRoute("/_authenticated/organization/settings")({
  component: Org,
});
