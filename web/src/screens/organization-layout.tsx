import { Outlet } from "@tanstack/react-router";

import { PageHeader } from "@/components/page-header";
import { PageTabs } from "@/components/page-tabs";

// OrganizationLayout is the consolidated /organization group — Org
// settings/Tenants/Usage & entitlements, previously three separate
// sidebar links. See RegistryLayout's doc for the general shape.
// Billing deliberately isn't a tab here — see Billing.dc.html's own
// note: it's a purchase flow reached only via "View plans" links, not a
// persistent nav destination.
export function OrganizationLayout() {
  return (
    <div>
      <PageHeader
        title="Organization"
        subtitle="Organization wide identity, tenants, and how close you are to plan limits."
      />
      <PageTabs
        tabs={[
          { to: "/organization/settings", label: "Settings" },
          { to: "/organization/tenants", label: "Tenants" },
          { to: "/organization/activity", label: "Activity" },
          { to: "/organization/usage", label: "Usage & entitlements" },
        ]}
      />
      <Outlet />
    </div>
  );
}
