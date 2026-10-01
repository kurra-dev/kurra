import { useId, useState, type KeyboardEvent } from "react";

import { Checkbox, getGroupCheckedState } from "@/components/checkbox";
import { EmptyState } from "@/components/empty-state";
import { Icon } from "@/components/icon";
import { TextInput } from "@/components/text-input";

import { filterGroups, type PermissionGroup } from "./roles-model";
import { rolesMessages as t } from "./roles.messages";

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
 * The permission picker: the catalog grouped by resource, a filter, and a select-all per group (over the rows the filter
 * leaves visible). Every key is a named checkbox, so the form's own dirty tracking sees each change. Rows the filter hides
 * stay mounted (hidden), so they still submit and still count.
 */
export function PermissionPicker({
  groups,
  selected,
  onChange,
  notHeld,
}: PermissionPickerProps) {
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
      className="grid gap-3"
      onKeyDown={stopSubmit}
      role="presentation"
    >
      <TextInput
        type="search"
        aria-label={t.pickerFilterLabel}
        placeholder={t.permissionsFilterPlaceholder}
        autoComplete="off"
        inputMode="search"
        leading={<Icon name="search" size={16} />}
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
  const id = useId();
  const picked = group.items.filter((i) => selected.has(i.key)).length;
  const pickedShown = visibleKeys.filter((k) => selected.has(k)).length;
  return (
    <section
      aria-labelledby={id}
      hidden={visibleKeys.length === 0}
      data-resource={group.resource}
      className="grid gap-1 rounded-control border border-border-default p-3"
    >
      <div className="flex items-center gap-3">
        <Checkbox
          checked={getGroupCheckedState(pickedShown, visibleKeys.length)}
          onCheckedChange={onToggleGroup}
          aria-label={t.groupSelect(group.label)}
        />
        <h2 id={id} className="m-0 flex-1 text-body-strong text-fg-default">
          {group.label}
        </h2>
        <span className="text-small text-fg-muted tabular-nums">
          {t.groupSummary(picked, group.items.length)}
        </span>
      </div>
      <ul className="m-0 grid list-none gap-0.5 p-0 pl-7">
        {group.items.map((item) => (
          <li key={item.key} hidden={!visibleKeys.includes(item.key)}>
            <Checkbox
              name="permissions"
              value={item.key}
              checked={selected.has(item.key)}
              onCheckedChange={(on) => onToggle(item.key, on)}
              description={
                notHeld?.has(item.key)
                  ? `${item.description} ${t.notHeldNote}`
                  : item.description
              }
            >
              <code className="text-mono">{item.key}</code>
            </Checkbox>
          </li>
        ))}
      </ul>
    </section>
  );
}
