import { Outlet } from "@tanstack/react-router";

import { PageHeader } from "@/components/page-header";
import { PageTabs } from "@/components/page-tabs";

// AccessLayout is the consolidated /access group — Users/Tokens/RBAC,
// previously three separate sidebar links. See RegistryLayout's doc for
// the general shape; RBAC's own existing /roles drill-in (a real nested
// route, not a tab) keeps working unchanged one level under /access/rbac.
export function AccessLayout() {
  return (
    <div>
      <PageHeader
        title="Access"
        subtitle="Who can act on this tenant, and with what."
      />
      <PageTabs
        tabs={[
          { to: "/access/users", label: "Members" },
          { to: "/access/tokens", label: "Tokens" },
          { to: "/access/rbac", label: "Permissions" },
          { to: "/access/rbac/roles", label: "Roles" },
        ]}
      />
      <Outlet />
    </div>
  );
}
