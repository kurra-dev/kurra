import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

export function useOrgBlockedMessages() {
  const { t } = useLingui();
  return useMemo(
    () => ({
      pageTitle: t({
        id: "org-blocked-packages.page-title",
        message: "Blocked packages",
        comment:
          "Heading of the organization page that lists package versions refused in any of its tenants.",
      }),
      documentTitle: t({
        id: "org-blocked-packages.document-title",
        message: "Blocked packages | kurra",
        comment: "Browser tab title of the organization blocked packages page.",
      }),
      routeKey: "organization/blocked",
      description: t({
        id: "org-blocked-packages.description",
        message:
          "Package versions kurra refused to serve in any tenant of this organization. To add an exception or re-check one, open it in that tenant.",
        comment:
          "Description under the heading of the organization blocked packages page.",
      }),
      filterTenant: t({
        id: "org-blocked-packages.filter-tenant",
        message: "Tenant",
        comment:
          "Filter label: the tenant a blocked package belongs to. Also the start of the applied filter chip.",
      }),
      drawerDescription: t({
        id: "org-blocked-packages.drawer-description",
        message:
          "Why kurra refused this package version in this tenant. This view is read-only.",
        comment:
          "Description under the title of the organization blocked package drawer.",
      }),
      noPermissionTitle: t({
        id: "org-blocked-packages.no-permission-title",
        message: "You need access to view blocked packages",
        comment:
          "Title shown when the person may not see the organization's blocked packages.",
      }),
      noPermissionDescription: t({
        id: "org-blocked-packages.no-permission-description",
        message:
          "The organization-wide list is visible to organization owners and auditors. Ask an owner for access.",
        comment:
          "Description shown when the person may not see the organization's blocked packages.",
      }),
    }),
    [t],
  );
}
