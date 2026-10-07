import { CreateEditField } from "@/components/create-edit-form";
import { FieldDescription, FieldLabel } from "@/components/field";
import { Link } from "@/components/link";
import { NumberInput } from "@/components/number-input";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
} from "@/components/select";
import { Switch } from "@/components/switch";

import { settingName } from "./form-fields";
import { fieldValue, type SettingField } from "./settings-model";

export interface SettingControlProps {
  field: SettingField;
  /** The registry's settings object (edit), or empty (create). */
  settings: Record<string, unknown>;
  /** Where the page that sets up the tenant's object storage lives, for a field whose help points there. */
  storageHref?: string | undefined;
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
  return (
    <CreateEditField name={name}>
      <FieldLabel>{field.label}</FieldLabel>
      <NumberInput
        name={name}
        {...(current !== "" ? { defaultValue: Number(current) } : {})}
        min={field.min}
        max={field.max}
      />
      <FieldDescription>{field.help}</FieldDescription>
    </CreateEditField>
  );
}
