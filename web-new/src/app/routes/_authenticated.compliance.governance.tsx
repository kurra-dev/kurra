import { createFileRoute, redirect } from "@tanstack/react-router";

// Manual decisions live on the Blocked packages page now. The old path (bookmarks, links from older pages) lands on its
// Manual blocks view.
export const Route = createFileRoute("/_authenticated/compliance/governance")({
  beforeLoad: () => {
    throw redirect({
      to: "/compliance/blocked",
      search: { view: "manual" },
      replace: true,
    });
  },
});
