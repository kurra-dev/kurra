import { useState } from "react";

import { Checkbox } from "@/components/checkbox";
import { CreateEditField } from "@/components/create-edit-form";
import { FieldDescription, FieldLabel } from "@/components/field";
import { NumberInput } from "@/components/number-input";

import { useLifetimeMessages } from "./account.messages";
import {
  lifetimeHelper,
  mayNeverExpire,
  type TokenLifetimePolicy,
} from "./token-lifetime";

/**
 * How long the token lasts, inside a create form: days with the default filled in, and, only while no longest lifetime
 * is set, a checkbox for a token that never expires. Choosing it takes the days field away rather than greying it out.
 */
export function TokenLifetimeField({
  policy,
}: {
  policy: TokenLifetimePolicy;
}) {
  const m = useLifetimeMessages();
  const [never, setNever] = useState(false);
  return (
    <>
      {never ? null : (
        <CreateEditField name="days" required>
          <FieldLabel>{m.label}</FieldLabel>
          <NumberInput
            name="days"
            defaultValue={policy.defaultDays}
            min={1}
            {...(policy.ceilingDays !== null
              ? { max: policy.ceilingDays }
              : {})}
            unit={m.unit}
          />
          <FieldDescription>{lifetimeHelper(policy, m)}</FieldDescription>
        </CreateEditField>
      )}
      {mayNeverExpire(policy) ? (
        <Checkbox
          name="never"
          value="true"
          checked={never}
          onCheckedChange={setNever}
        >
          {m.never}
        </Checkbox>
      ) : null}
    </>
  );
}
