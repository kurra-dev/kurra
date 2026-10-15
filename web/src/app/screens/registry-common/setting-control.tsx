import { useEffect, useRef, useState } from "react";

import { Checkbox, CheckboxGroup } from "@/components/checkbox";
import { CreateEditField } from "@/components/create-edit-form";
import { FieldDescription, FieldLabel } from "@/components/field";
import { Link } from "@/components/link";
import { MultiSelect } from "@/components/multi-select";
import { NumberInput } from "@/components/number-input";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
} from "@/components/select";
import { Switch } from "@/components/switch";
import { TagInput } from "@/components/tag-input";

import { settingName } from "./form-fields";
import {
  fieldValue,
  validListEntry,
  type SettingField,
} from "./settings-model";

export interface SettingControlProps {
  field: SettingField;
  /** The registry's settings object (edit), or empty (create). */
  settings: Record<string, unknown>;
  /** Where the page that sets up the tenant's object storage lives, for a field whose help points there. */
  storageHref?: string | undefined;
}

/**
 * Controls that hold several values carry them in hidden inputs, which fire no event when a value is added or
 * removed, so the form wouldn't see the change. The box this returns says so with an input event of its own.
 */
function useValueEvents(initial: readonly string[]) {
  const [value, setValue] = useState(initial);
  const box = useRef<HTMLDivElement>(null);
  const changed = useRef(false);
  useEffect(() => {
    if (!changed.current) return;
    box.current?.dispatchEvent(new Event("input", { bubbles: true }));
  }, [value]);
  return {
    box,
    onValueChange: (next: readonly string[]) => {
      changed.current = true;
      setValue(next);
    },
  };
}

/** The entries of a free-form list setting, as chips. */
function ListInput({
  field,
  name,
  initial,
}: {
  field: Extract<SettingField, { type: "list" }>;
  name: string;
  initial: readonly string[];
}) {
  const { box, onValueChange } = useValueEvents(initial);
  return (
    <div ref={box}>
      <TagInput
        variant="validated"
        name={name}
        defaultValue={initial}
        placeholder={field.placeholder}
        onValueChange={onValueChange}
        validateEntry={(entry) =>
          validListEntry(field, entry)
            ? null
            : { tone: "error", message: field.invalid }
        }
      />
    </div>
  );
}

/** A group holds 2 to 6 options and the multi-select 7 to 50 (CHK-08, MSL). */
const GROUP_MAX = 6;

/** Several of a fixed set: checkboxes for a few, a searchable multi-select for more. */
function ChoicesInput({
  field,
  name,
  initial,
}: {
  field: Extract<SettingField, { type: "choices" }>;
  name: string;
  initial: readonly string[];
}) {
  const { box, onValueChange } = useValueEvents(initial);
  return (
    <div ref={box}>
      {field.options.length <= GROUP_MAX ? (
        <CheckboxGroup
          name={name}
          defaultValue={initial}
          onValueChange={onValueChange}
          aria-label={field.label}
        >
          {field.options.map((o) => (
            <Checkbox key={o.value} value={o.value}>
              {o.label}
            </Checkbox>
          ))}
        </CheckboxGroup>
      ) : (
        <MultiSelect
          name={name}
          options={field.options.map((o) => ({ ...o, mono: true }))}
          defaultValue={initial}
          onValueChange={onValueChange}
        />
      )}
    </div>
  );
}

/** One ecosystem setting, or the delivery mode, as a form field. */
export function SettingControl({
  field,
  settings,
  storageHref,
}: SettingControlProps) {
  const name = settingName(field.key);
  const current = fieldValue(settings, field);
  if (field.type === "switch")
    return (
      <CreateEditField name={name}>
        <Switch
          name={name}
          defaultChecked={current === true}
          description={field.help}
        >
          {field.label}
        </Switch>
      </CreateEditField>
    );
  if (field.type === "select")
    return (
      <CreateEditField name={name}>
        <FieldLabel>{field.label}</FieldLabel>
        <Select
          name={name}
          defaultValue={String(current)}
          disabled={field.disabled === true}
        >
          <SelectTrigger />
          <SelectContent>
            {field.options.map((o) => (
              <SelectItem
                key={o.value}
                value={o.value}
                disabled={o.disabled === true}
              >
                {o.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <FieldDescription>
          {field.help}
          {field.link && storageHref ? (
            <>
              {" "}
              <Link href={storageHref}>{field.link.label}</Link>
            </>
          ) : null}
        </FieldDescription>
        {field.notes?.map((note) => (
          <FieldDescription key={note}>{note}</FieldDescription>
        ))}
      </CreateEditField>
    );
  if (field.type === "choices")
    return (
      <CreateEditField name={name}>
        <FieldLabel>{field.label}</FieldLabel>
        <ChoicesInput
          field={field}
          name={name}
          initial={current as readonly string[]}
        />
        <FieldDescription>{field.help}</FieldDescription>
      </CreateEditField>
    );
  if (field.type === "list")
    return (
      <CreateEditField name={name}>
        <FieldLabel>{field.label}</FieldLabel>
        <ListInput
          field={field}
          name={name}
          initial={current as readonly string[]}
        />
        <FieldDescription>{field.help}</FieldDescription>
      </CreateEditField>
    );
  return (
    <CreateEditField name={name}>
      <FieldLabel>{field.label}</FieldLabel>
      <NumberInput
        name={name}
        {...(current !== "" ? { defaultValue: Number(current) } : {})}
        min={field.min}
        max={field.max}
        unit={field.unit}
        {...(field.placeholder
          ? {
              placeholder: field.placeholder,
              valueChars: Math.max(6, field.placeholder.length),
            }
          : {})}
      />
      <FieldDescription>{field.help}</FieldDescription>
    </CreateEditField>
  );
}
