import { createFileRoute } from "@tanstack/react-router";

import { Credentials } from "@/screens/credentials";

export const Route = createFileRoute("/_authenticated/credentials")({
  component: Credentials,
});
