import { createFileRoute } from "@tanstack/react-router";

import { RegistryAccess } from "@/screens/registry-access";

export const Route = createFileRoute("/_authenticated/registry/access")({
  component: RegistryAccess,
});
