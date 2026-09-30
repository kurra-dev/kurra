import { CreateEditField } from "@/components/create-edit-form";
import { FieldDescription, FieldLabel } from "@/components/field";
import { NumberInput } from "@/components/number-input";

import { lifetimeMessages, type TokenLifetimePolicy } from "./token-lifetime";

export function TokenLifetimeField({
  policy,
}: {
  policy: TokenLifetimePolicy;
}) {
  return (
    <CreateEditField name="days" required={policy.defaultDays !== null}>
      <FieldLabel>{lifetimeMessages.label}</FieldLabel>
      <NumberInput
        name="days"
        {...(policy.defaultDays !== null
          ? { defaultValue: policy.defaultDays }
          : {})}
        placeholder={
          policy.defaultDays === null ? lifetimeMessages.noExpiry : undefined
        }
        min={1}
        {...(policy.ceilingDays !== null ? { max: policy.ceilingDays } : {})}
        unit={lifetimeMessages.unit}
      />
      <FieldDescription>{lifetimeMessages.helper(policy)}</FieldDescription>
    </CreateEditField>
  );
}
