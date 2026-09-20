import { createFileRoute } from "@tanstack/react-router";

import { SecurityAdvisories } from "@/screens/security-advisories";

export const Route = createFileRoute("/_authenticated/compliance/security")({
  component: SecurityAdvisories,
});
