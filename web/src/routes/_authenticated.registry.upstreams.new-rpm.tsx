import { createFileRoute } from "@tanstack/react-router";

import { AddSlugUpstream } from "@/screens/add-slug-upstream";

export const Route = createFileRoute("/_authenticated/registry/upstreams/new-rpm")({
  component: () => <AddSlugUpstream ecosystem="rpm" />,
});
