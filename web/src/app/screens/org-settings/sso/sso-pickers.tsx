import { Field, FieldLabel } from "@/components/field";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
} from "@/components/select";

import { useAuth } from "../../../lib/auth";
import { useOrgTenantRoles } from "../../../lib/queries/roles";
import type { SsoConnection } from "../../../lib/types-sso";
import { roleOptions, withCurrentRole } from "../../members/members-model";
import { RolePicker } from "../../members/role-picker";
import { ORG_TENANTS_READ } from "./sso-model";
import { useSsoRulesMessages } from "./sso-rules.messages";

export interface TenantOption {
  id: string;
  name: string;
}

/**
 * The connection a view of the rules looks at: a select when the organization has several, else its name only. Draws
 * nothing without a connection.
 */
export function ConnectionPicker({
  connections,
  value,
  onChange,
}: {
  connections: readonly SsoConnection[];
  value: SsoConnection | undefined;
  onChange: (connectionId: string) => void;
}) {
  const t = useSsoRulesMessages();
  if (!value) return null;
  if (connections.length < 2)
    return (
      <p className="m-0 text-small text-fg-muted" data-slot="sso-connection">
        {t.connectionName(value.name)}
      </p>
    );
  return (
    <Field className="max-w-80" data-slot="sso-connection">
      <FieldLabel>{t.connectionLabel}</FieldLabel>
      <Select
        name="connection"
        value={value.id}
        onValueChange={(next) => {
          if (next) onChange(next);
        }}
      >
        <SelectTrigger aria-label={t.connectionLabel} />
        <SelectContent>
          {connections.map((c) => (
            <SelectItem key={c.id} value={c.id}>
              {c.name}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    </Field>
  );
}

/**
 * The roles of one tenant: the system roles always, plus that tenant's custom roles, read from the organization. The
 * current value stays offered even when it is not listed.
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
  const { me } = useAuth();
  const readable = tenantId !== "" && me.permissions.includes(ORG_TENANTS_READ);
  const roles = useOrgTenantRoles(me.organization.id, tenantId, readable);
  return (
    <RolePicker
      name={name}
      options={withCurrentRole(
        roleOptions(readable ? roles.data : undefined),
        value,
      )}
      value={value}
      onChange={onChange}
    />
  );
}
