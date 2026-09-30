import { useMemo } from "react";

import {
  CommandPalette,
  type CommandDestination,
} from "@/components/command-palette";

import {
  NAV_SECTIONS,
  SEARCH_ITEM,
  hrefFor,
  visibleItems,
  type NavAccess,
} from "./nav";
import { useNavigateToHref } from "./navigate";
import { searchPageHref, usePaletteSearchPackages } from "./palette-search";

export function AppCommandPalette({
  open,
  onOpenChange,
  access,
  tenantName,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  access: NavAccess;
  tenantName: string;
}) {
  const navigate = useNavigateToHref();
  const searchPackages = usePaletteSearchPackages();
  const destinations = useMemo<CommandDestination[]>(() => {
    const sectionLabel = new Map(NAV_SECTIONS.map((s) => [s.id, s.label]));
    const sectionIcon = new Map(NAV_SECTIONS.map((s) => [s.id, s.icon]));
    // `g` then a letter lands on a section's first visible sub-link (SHL-18).
    const chains: Record<string, string> = {
      registry: "g r",
      access: "g a",
      compliance: "g c",
      organization: "g o",
    };
    const seen = new Set<string>();
    return [
      {
        id: SEARCH_ITEM.id,
        label: SEARCH_ITEM.label,
        href: hrefFor(SEARCH_ITEM),
        icon: "section-search" as const,
        chain: "g s",
        keywords: ["packages", "find"],
      },
      ...visibleItems(access).map((i) => {
        const first = !seen.has(i.section);
        seen.add(i.section);
        return {
          id: i.id,
          label: i.label,
          href: hrefFor(i),
          context: sectionLabel.get(i.section),
          icon: sectionIcon.get(i.section),
          chain: first ? chains[i.section] : undefined,
          keywords: i.keywords,
        };
      }),
    ];
  }, [access]);

  return (
    <CommandPalette
      open={open}
      onOpenChange={onOpenChange}
      destinations={destinations}
      tenant={tenantName}
      searchPackages={searchPackages}
      searchPageHref={searchPageHref}
      onSelect={(event) => {
        if (!event.href) return;
        if (event.newTab) {
          window.open(event.href, "_blank", "noopener");
          return;
        }
        navigate(event.href);
      }}
    />
  );
}
