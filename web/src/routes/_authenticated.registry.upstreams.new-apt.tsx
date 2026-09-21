import { createFileRoute } from "@tanstack/react-router";

import { AddAptUpstream } from "@/screens/add-apt-upstream";

export const Route = createFileRoute("/_authenticated/registry/upstreams/new-apt")({
  component: AddAptUpstream,
});
