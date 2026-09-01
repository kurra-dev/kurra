import { createFileRoute } from "@tanstack/react-router";

import { Settings } from "@/screens/settings";

export const Route = createFileRoute("/_authenticated/settings")({
  component: Settings,
});
