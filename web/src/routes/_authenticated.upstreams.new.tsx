import { createFileRoute } from "@tanstack/react-router";

import { AddUpstream } from "@/screens/add-upstream";

export const Route = createFileRoute("/_authenticated/upstreams/new")({
  component: AddUpstream,
});
