import { useState, type KeyboardEvent } from "react";

import { Button } from "@/components/button";
import { Checkbox } from "@/components/checkbox";
import { EmptyState } from "@/components/empty-state";
import { FormLayoutLegend, FormLayoutSection } from "@/components/form-layout";
import { Icon } from "@/components/icon";
import { TextInput, TextInputAdornment } from "@/components/text-input";

import { filterGroups, type PermissionGroup } from "./roles-model";
import { useRolesMessages } from "./roles.messages";

export interface PermissionPickerProps {
  /** The whole assignable catalog, grouped by resource. */
  groups: readonly PermissionGroup[];
  selected: ReadonlySet<string>;
  onChange: (next: Set<string>) => void;
  /** Keys the person signed in does not hold themselves (noted on the row, still selectable). */
  notHeld?: ReadonlySet<string>;
}

// Enter in the filter must not submit the role form around it.
const stopSubmit = (e: KeyboardEvent<HTMLDivElement>) => {
  if (e.key === "Enter" && (e.target as HTMLElement).tagName === "INPUT")
    e.preventDefault();
};

/**
 * The permission picker: the catalog in compact group cards (a bordered fieldset whose legend sits on the top border, the
 * old console's layout), a filter, and a select-all per group over the rows the filter leaves visible. Every key is a named
 * checkbox, so the form's own dirty tracking sees each change. Rows the filter hides stay mounted (hidden), so they still
 * submit and still count.
 */
export function PermissionPicker({
  groups,
  selected,
  onChange,
  notHeld,
}: PermissionPickerProps) {
  const t = useRolesMessages();
  const [query, setQuery] = useState("");
  const visible = filterGroups(groups, query);
  const set = (keys: readonly string[], on: boolean) => {
    const next = new Set(selected);
    for (const k of keys) {
      if (on) next.add(k);
      else next.delete(k);
    }
    onChange(next);
  };

  return (
    <div
      data-slot="permission-picker"
      className="grid gap-4"
      onKeyDown={stopSubmit}
      role="presentation"
    >
      <TextInput
        type="search"
        aria-label={t.pickerFilterLabel}
        placeholder={t.permissionsFilterPlaceholder}
        autoComplete="off"
        inputMode="search"
        className="gap-2 ps-3 pe-3 text-fg-muted"
        inputClassName="px-0"
        leading={
          <TextInputAdornment bleed>
            <Icon name="search" size={16} />
          </TextInputAdornment>
        }
        value={query}
        onValueChange={setQuery}
      />
      {query.trim() && visible.length === 0 ? (
        <EmptyState
          variant="no-results"
          size="sm"
          level={4}
          title={t.noPermissionMatchTitle}
          description={t.noPermissionMatchDescription}
        />
      ) : null}
      {groups.map((g) => {
        const keys =
          visible
            .find((v) => v.resource === g.resource)
            ?.items.map((i) => i.key) ?? [];
        return (
          <Group
            key={g.resource}
            group={g}
            visibleKeys={keys}
            selected={selected}
            notHeld={notHeld}
            onToggleGroup={(on) => set(keys, on)}
            onToggle={(key, on) => set([key], on)}
          />
        );
      })}
    </div>
  );
}

function Group({
  group,
  visibleKeys,
  selected,
  notHeld,
  onToggleGroup,
  onToggle,
}: {
  group: PermissionGroup;
  visibleKeys: readonly string[];
  selected: ReadonlySet<string>;
  notHeld: ReadonlySet<string> | undefined;
  onToggleGroup: (on: boolean) => void;
  onToggle: (key: string, on: boolean) => void;
}) {
  const t = useRolesMessages();
  const picked = group.items.filter((i) => selected.has(i.key)).length;
  const pickedShown = visibleKeys.filter((k) => selected.has(k)).length;
  const allShown = visibleKeys.length > 0 && pickedShown === visibleKeys.length;
  return (
    <FormLayoutSection
      hidden={visibleKeys.length === 0}
      data-resource={group.resource}
      className="relative gap-0 rounded-control border border-solid border-border-default px-3 pb-2 pt-0"
    >
      <FormLayoutLegend className="mb-0 h-6 px-1.5 leading-6 text-body-strong">
        {group.label}
        <span className="ms-2 text-small font-normal text-fg-muted tabular-nums">
          {t.groupSummary(picked, group.items.length)}
        </span>
      </FormLayoutLegend>
      <Button
        type="button"
        variant="ghost"
        data-slot="group-select"
        aria-label={
          allShown
            ? t.groupClearLabel(group.label)
            : t.groupSelectLabel(group.label)
        }
        onClick={() => onToggleGroup(!allShown)}
        className="absolute end-3 -top-3 h-6 min-w-0 -translate-y-1/2 bg-bg-surface px-1.5 text-small after:absolute after:-inset-x-1 after:-inset-y-1 after:content-[''] pointer-coarse:after:-inset-y-3"
      >
        {allShown ? t.groupClear : t.groupSelect}
      </Button>
      <ul className="m-0 grid list-none gap-x-4 gap-y-0 p-0 @min-[640px]/vp:grid-cols-2">
        {group.items.map((item) => (
          <li key={item.key} hidden={!visibleKeys.includes(item.key)}>
            <Checkbox
              name="permissions"
              value={item.key}
              checked={selected.has(item.key)}
              onCheckedChange={(on) => onToggle(item.key, on)}
              description={
                notHeld?.has(item.key)
                  ? t.notHeldDescription(item.description)
                  : item.description
              }
            >
              <code className="text-mono font-semibold">{item.key}</code>
            </Checkbox>
          </li>
        ))}
      </ul>
    </FormLayoutSection>
  );
}
