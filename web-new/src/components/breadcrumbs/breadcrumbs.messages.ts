// Default English copy (CC-36).
export type BreadcrumbsMessages = {
  navLabel: string;
  showMoreLabel: (hiddenCount: number) => string;
  parentLinkName: (label: string) => string;
};

export const breadcrumbsMessages: BreadcrumbsMessages = {
  navLabel: "Breadcrumb",
  showMoreLabel: (hiddenCount) =>
    hiddenCount === 1
      ? "Show 1 more level"
      : `Show ${String(hiddenCount)} more levels`,
  parentLinkName: (label) => `Back to ${label}`,
};
