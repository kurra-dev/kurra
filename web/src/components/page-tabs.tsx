import { Link, useRouterState } from "@tanstack/react-router";

import { cn } from "@/lib/utils";

const inactiveClass =
  "-mb-px border-b-2 border-transparent pb-2.5 text-sm font-semibold text-text-muted hover:text-text";
const activeClass =
  "-mb-px border-b-2 border-accent pb-2.5 text-sm font-semibold text-accent";

// PageTabs is the horizontal tab bar a consolidated group page (Registry/
// Access/Organization — see the *-layout.tsx screens) renders below its
// own PageHeader, matching the wireframes' own .tabbar/.tab shape
// (RegistryOCIMirrors.dc.html etc.) — real <Link>s to sibling routes,
// not client-side-only tab state, so each tab stays a real, bookmarkable
// URL (governance.tsx's own Isolated/Denylisted tabs are the precedent
// for client-state tabs; these are a level up, switching between whole
// screens with their own routes, so a real Link is the right primitive).
//
// Deliberately computes its own active/inactive className from the
// current pathname rather than TanStack Router's own Link activeProps:
// activeProps merges onto the base className instead of replacing it,
// so an active tab ends up with BOTH border-transparent/border-accent
// and text-text-muted/text-accent on the same element — Tailwind's own
// generated stylesheet order (not JSX source order) then decides which
// of each conflicting pair wins, and in practice the "inactive" one
// does, silently hiding the active state (confirmed live: the current
// tab visually matched the inactive ones exactly). Computing one
// unambiguous className avoids the conflict entirely.
export function PageTabs({
  tabs,
}: {
  tabs: { to: string; label: string }[];
}) {
  const pathname = useRouterState({ select: (s) => s.location.pathname });

  return (
    <div role="tablist" className="mb-5 flex gap-5 border-b border-border">
      {tabs.map((tab) => {
        const isActive = pathname === tab.to || pathname.startsWith(`${tab.to}/`);
        return (
          <Link
            key={tab.to}
            to={tab.to}
            role="tab"
            aria-selected={isActive}
            className={cn(isActive ? activeClass : inactiveClass)}
          >
            {tab.label}
          </Link>
        );
      })}
    </div>
  );
}
