import { createFileRoute } from "@tanstack/react-router";

import { PackageBrowser } from "@/screens/package-browser";

export const Route = createFileRoute("/_authenticated/packages/")({
  component: PackageBrowser,
});
