import { createFileRoute } from "@tanstack/react-router";

import { Policies } from "@/screens/policies";

export const Route = createFileRoute("/_authenticated/compliance/policies")({
  component: Policies,
});
