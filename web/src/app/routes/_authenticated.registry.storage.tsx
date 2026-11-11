import { createFileRoute } from "@tanstack/react-router";

import { requireTenant } from "../lib/guards";
import { useNavigationBlocker } from "../lib/use-navigation-blocker";
import { ObjectStorage, prefetchStorage } from "../screens/storage";

// The tenant's object storage. Reading needs bucket:read, changing bucket:write and the connection test bucket:test: the page and
// the API check them. The form's unsaved-changes guard also covers leaving the page.
export const Route = createFileRoute("/_authenticated/registry/storage")({
  beforeLoad: ({ context }) => ({ me: requireTenant(context.me) }),
  loader: ({ context }) => prefetchStorage(context.queryClient, context.me),
  component: RouteComponent,
});

function RouteComponent() {
  const { navigationBlocker } = useNavigationBlocker();
  return <ObjectStorage navigationBlocker={navigationBlocker} />;
}
