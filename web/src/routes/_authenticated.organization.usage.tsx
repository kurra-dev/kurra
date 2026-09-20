import { createFileRoute } from "@tanstack/react-router";

import { Usage } from "@/screens/usage";

export const Route = createFileRoute("/_authenticated/organization/usage")({
  component: Usage,
});
