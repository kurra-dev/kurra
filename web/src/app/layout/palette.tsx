import { useMemo } from "react";

import {
  CommandPalette,
  type CommandDestination,
} from "@/components/command-palette";
import { useLocale } from "@/lib/i18n";

import {
  NAV_SECTIONS,
  SEARCH_ITEM,
  hrefFor,
  keywordsOf,
  labelOf,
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
  const { locale } = useLocale();
  const destinations = useMemo<CommandDestination[]>(() => {
    const sectionLabel = new Map(
      NAV_SECTIONS.map((s) => [s.id, labelOf(s.label)]),
    );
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
        label: labelOf(SEARCH_ITEM.label),
        href: hrefFor(SEARCH_ITEM),
        icon: "section-search" as const,
        chain: "g s",
        keywords: keywordsOf(SEARCH_ITEM),
      },
      ...visibleItems(access).map((i) => {
        const first = !seen.has(i.section);
        seen.add(i.section);
        return {
          id: i.id,
          label: labelOf(i.label),
          href: hrefFor(i),
          context: sectionLabel.get(i.section),
          icon: sectionIcon.get(i.section),
          chain: first ? chains[i.section] : undefined,
          keywords: keywordsOf(i),
        };
      }),
    ];
    // `locale` is not read here: the labels resolve against the active locale, so a locale change must rebuild them.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [access, locale]);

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
