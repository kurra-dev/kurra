import { createFileRoute } from "@tanstack/react-router";

import { Upstreams } from "@/screens/upstreams";

export const Route = createFileRoute("/_authenticated/registry/upstreams/")({
  component: Upstreams,
});
