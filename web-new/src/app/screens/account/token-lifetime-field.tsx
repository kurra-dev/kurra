import { CreateEditField } from "@/components/create-edit-form";
import { FieldDescription, FieldLabel } from "@/components/field";
import { NumberInput } from "@/components/number-input";

import { useLifetimeMessages } from "./account.messages";
import type { TokenLifetimePolicy } from "./token-lifetime";

export function TokenLifetimeField({
  policy,
}: {
  policy: TokenLifetimePolicy;
}) {
  const m = useLifetimeMessages();
  return (
    <CreateEditField name="days" required={policy.defaultDays !== null}>
      <FieldLabel>{m.label}</FieldLabel>
      <NumberInput
        name="days"
        {...(policy.defaultDays !== null
          ? { defaultValue: policy.defaultDays }
          : {})}
        placeholder={policy.defaultDays === null ? m.noExpiry : undefined}
        min={1}
        {...(policy.ceilingDays !== null ? { max: policy.ceilingDays } : {})}
        unit={m.unit}
      />
      <FieldDescription>
        {policy.defaultDays === null || policy.ceilingDays === null
          ? m.helperOptional
          : m.helperCapped(policy.ceilingDays, policy.defaultDays)}
      </FieldDescription>
    </CreateEditField>
  );
}
