import type { ReactNode } from "react";

// level "page" (default) is the one-per-route <h1> every standalone
// screen already used. "panel" is the smaller <h2> a screen renders
// when it's nested under a consolidated tabbed page (Registry/Access/
// Organization — see the *-layout.tsx screens) whose own PageHeader
// already carries the real page-level <h1>; two stacked <h1>s would be
// both a visual and semantic-HTML duplicate. Matches the wireframes'
// own two-level heading shape (RegistryOCIMirrors.dc.html's page-h1
// "Registry" + panel-title "OCI mirrors").
export function PageHeader({
  title,
  subtitle,
  action,
  level = "page",
}: {
  title: string;
  subtitle?: string;
  action?: ReactNode;
  level?: "page" | "panel";
}) {
  const Heading = level === "page" ? "h1" : "h2";
  return (
    <div className="mb-4 flex items-start justify-between gap-4">
      <div>
        <Heading
          className={level === "page" ? "text-xl font-semibold" : "text-base font-semibold"}
        >
          {title}
        </Heading>
        {subtitle && <p className="text-sm text-text-muted">{subtitle}</p>}
      </div>
      {action}
    </div>
  );
}
