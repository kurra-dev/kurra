import { createFileRoute } from "@tanstack/react-router";

import { Tokens } from "@/screens/tokens";

export const Route = createFileRoute("/_authenticated/access/tokens")({
  component: Tokens,
});
