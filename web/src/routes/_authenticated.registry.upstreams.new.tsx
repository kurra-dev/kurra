import { createFileRoute } from "@tanstack/react-router";

import { AddUpstream } from "@/screens/add-upstream";

export const Route = createFileRoute("/_authenticated/registry/upstreams/new")({
  component: AddUpstream,
});
