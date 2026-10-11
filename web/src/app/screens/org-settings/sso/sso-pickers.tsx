import {
  Combobox,
  ComboboxContent,
  ComboboxField,
  ComboboxInput,
  ComboboxItem,
} from "@/components/combobox";
import { Radio, RadioGroup } from "@/components/radio";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
} from "@/components/select";

import { useTenantRoles } from "../../../lib/queries/roles";
import { roleOptions } from "../../members/members-model";
import { RolePicker } from "../../members/role-picker";
import { useSsoMessages } from "./sso.messages";

const SELECT_FROM = 5;
const COMBOBOX_FROM = 12;

export interface TenantOption {
  id: string;
  name: string;
}

/** One tenant of the organization. */
export function TenantPicker({
  tenants,
  value,
  onChange,
  name,
  label,
  invalid,
}: {
  tenants: readonly TenantOption[];
  value: string;
  onChange: (tenantId: string) => void;
  name: string;
  label: string;
  invalid?: boolean;
}) {
  const t = useSsoMessages();
  // The design system's sizes: radios for up to 4 options (RAD-01), a select for 5 to 12 (SEL-01), a combobox above.
  if (tenants.length < SELECT_FROM) {
    return (
      <fieldset className="m-0 min-w-0 border-0 p-0">
        <legend className="sr-only">{label}</legend>
        <RadioGroup
          aria-label={label}
          name={name}
          value={value}
          onValueChange={(next) => onChange(next ?? "")}
        >
          {tenants.map((o) => (
            <Radio key={o.id} value={o.id}>
              {o.name}
            </Radio>
          ))}
        </RadioGroup>
      </fieldset>
    );
  }
  if (tenants.length > COMBOBOX_FROM) {
    return (
      <Combobox
        fieldName={label}
        value={value || null}
        total={tenants.length}
        onValueChange={(next) => onChange(next ?? "")}
      >
        <ComboboxField>
          <ComboboxInput
            name={name}
            aria-label={label}
            {...(invalid ? { invalid } : {})}
          />
        </ComboboxField>
        <ComboboxContent>
          {tenants.map((o) => (
            <ComboboxItem key={o.id} value={o.id} label={o.name} />
          ))}
        </ComboboxContent>
      </Combobox>
    );
  }
  return (
    <Select
      name={name}
      value={value || null}
      onValueChange={(next) => onChange(next ?? "")}
    >
      <SelectTrigger
        aria-label={label}
        placeholder={t.mapTenantPlaceholder}
        {...(invalid ? { invalid } : {})}
      />
      <SelectContent>
        {tenants.map((o) => (
          <SelectItem key={o.id} value={o.id}>
            {o.name}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}

/**
 * The roles of one tenant: the system roles always, plus that tenant's custom roles when its role list can be read
 * (custom roles belong to a tenant, so the choice follows the tenant picked beside it).
 */
export function TenantRolePicker({
  tenantId,
  value,
  onChange,
  name,
}: {
  tenantId: string;
  value: string;
  onChange: (role: string) => void;
  name: string;
}) {
  const roles = useTenantRoles(tenantId, tenantId !== "");
  return (
    <RolePicker
      name={name}
      options={roleOptions(roles.data)}
      value={value}
      onChange={onChange}
    />
  );
}
