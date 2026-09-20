import { createFileRoute } from "@tanstack/react-router";

import { Users } from "@/screens/users";

export const Route = createFileRoute("/_authenticated/access/users")({
  component: Users,
});
