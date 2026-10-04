import {
  Combobox,
  ComboboxContent,
  ComboboxField,
  ComboboxInput,
  ComboboxItem,
} from "@/components/combobox";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
} from "@/components/select";

import { COMBOBOX_FROM, type RoleOption } from "./members-model";
import { useMembersMessages } from "./members.messages";

export interface RolePickerProps {
  options: readonly RoleOption[];
  value: string;
  onChange: (next: string) => void;
  /** The name the field's error is keyed by. */
  name?: string;
}

/**
 * One role from the five system roles and the tenant's custom roles. A short list is a grouped select; a long one (many
 * custom roles) is a searchable combobox, so the picker never becomes a wall of options.
 */
export function RolePicker({
  options,
  value,
  onChange,
  name = "role",
}: RolePickerProps) {
  const t = useMembersMessages();
  if (options.length > COMBOBOX_FROM) {
    return (
      <Combobox
        fieldName={t.roleLabel}
        value={value}
        total={options.length}
        onValueChange={(next) => {
          if (next) onChange(next);
        }}
      >
        <ComboboxField>
          <ComboboxInput name={name} aria-label={t.roleLabel} />
        </ComboboxField>
        <ComboboxContent>
          {options.map((o) => (
            <ComboboxItem
              key={o.name}
              value={o.name}
              label={t.roleName(o.name)}
              secondary={o.system ? undefined : t.customTag}
              keywords={o.description ? [o.description] : undefined}
            />
          ))}
        </ComboboxContent>
      </Combobox>
    );
  }
  const system = options.filter((o) => o.system);
  const custom = options.filter((o) => !o.system);
  return (
    <Select
      name={name}
      value={value}
      onValueChange={(next) => {
        if (next) onChange(next);
      }}
    >
      <SelectTrigger />
      <SelectContent>
        {custom.length === 0 ? (
          system.map((o) => (
            <SelectItem key={o.name} value={o.name}>
              {t.roleName(o.name)}
            </SelectItem>
          ))
        ) : (
          <>
            <SelectGroup label={t.systemGroup}>
              {system.map((o) => (
                <SelectItem key={o.name} value={o.name}>
                  {t.roleName(o.name)}
                </SelectItem>
              ))}
            </SelectGroup>
            <SelectGroup label={t.customGroup}>
              {custom.map((o) => (
                <SelectItem key={o.name} value={o.name}>
                  {o.name}
                </SelectItem>
              ))}
            </SelectGroup>
          </>
        )}
      </SelectContent>
    </Select>
  );
}
