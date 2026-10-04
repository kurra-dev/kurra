import { CountBadge } from "@/components/count-badge";
import { MultiSelect } from "@/components/multi-select";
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

const OPTIONS = PACKAGE_SEARCH_ECOSYSTEMS.map((value) => ({
  value,
  label: ecosystemLabel(value),
}));

/**
 * Results-mode form of the ecosystem facets: one toolbar-filter multi-select (MSL-06: applies when the popup
 * closes) with a count of the active ones. Like the pills it is derived from the text; `onChange` gets the
 * ecosystems to toggle, and the caller rewrites the text.
 */
export function EcosystemFilterSelect({
  active,
  onChange,
  className,
}: {
  active: ReadonlySet<string>;
  onChange: (toggle: readonly string[]) => void;
  className?: string;
}) {
  const m = usePackageBrowserMessages();
  return (
    <div
      data-slot="package-browser-ecosystem-filter"
      className={cn("flex items-center gap-2", className)}
    >
      <span className="text-small text-fg-muted" aria-hidden="true">
        {m.ecosystemFilter}
      </span>
      <CountBadge count={active.size} hideZero aria-hidden="true" />
      <MultiSelect
        variant="filter"
        aria-label={m.filtersLabel}
        placeholder={m.ecosystemAny}
        options={OPTIONS}
        value={[...active]}
        onValueChange={(next) => {
          const now = new Set(next);
          onChange([
            ...PACKAGE_SEARCH_ECOSYSTEMS.filter(
              (e) => active.has(e) !== now.has(e),
            ),
          ]);
        }}
        renderOption={(option) => (
          <>
            <EcosystemGlyphTile ecosystem={option.value} />
            {option.label}
          </>
        )}
      />
    </div>
  );
}
