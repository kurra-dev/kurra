import { createFileRoute } from "@tanstack/react-router";

import { Governance } from "@/screens/governance";

export const Route = createFileRoute("/_authenticated/compliance/governance")({
  component: Governance,
});
