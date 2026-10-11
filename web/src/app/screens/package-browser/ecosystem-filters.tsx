import { ToggleButton } from "@/components/toggle-button";
import { cn } from "@/lib/utils";

import { PACKAGE_SEARCH_ECOSYSTEMS } from "../../lib/types-packages";
import { ecosystemLabel } from "./ecosystem-map";
import { EcosystemGlyphTile } from "./ecosystems";
import { usePackageBrowserMessages } from "./package-browser.messages";

/**
 * The ecosystem facets: a view over the `ecosystem:` qualifiers in the query text (`active` is derived from it, a click rewrites it).
 * Each toggle sits in its own list item: twelve toggles are more than the four TGB-06 allows in one group, and
 * this row is a filter set, not a toolbar; see README "Deviations".
 */
export function EcosystemFilters({
  active,
  onToggle,
  className,
}: {
  active: ReadonlySet<string>;
  onToggle: (ecosystem: string) => void;
  className?: string;
}) {
  const m = usePackageBrowserMessages();
  return (
    <ul
      aria-label={m.filtersLabel}
      className={cn(
        "m-0 flex list-none flex-wrap justify-center gap-2 p-0",
        className,
      )}
    >
      {PACKAGE_SEARCH_ECOSYSTEMS.map((ecosystem) => (
        <li key={ecosystem}>
          <ToggleButton
            pressed={active.has(ecosystem)}
            onPressedChange={() => onToggle(ecosystem)}
            leading={<EcosystemGlyphTile ecosystem={ecosystem} />}
          >
            {ecosystemLabel(ecosystem)}
          </ToggleButton>
        </li>
      ))}
    </ul>
  );
}
