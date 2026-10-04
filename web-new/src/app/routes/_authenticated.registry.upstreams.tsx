import { createFileRoute, redirect } from "@tanstack/react-router";

import { validateMirrorsSearch } from "../screens/mirrors";

// Upstreams became Mirrors. The old path (bookmarks, links from the old console and from package pages written before the
// rename) lands on the Mirrors page; `upstream=<id>` becomes `mirror=<id>`, the other params are kept.
export const Route = createFileRoute("/_authenticated/registry/upstreams")({
  validateSearch: (search: Record<string, unknown>) => search,
  beforeLoad: ({ search }) => {
    const { upstream, ...rest } = search;
    throw redirect({
      to: "/registry/mirrors",
      search: validateMirrorsSearch({
        ...rest,
        mirror: rest.mirror ?? upstream,
      }),
      replace: true,
    });
  },
});
