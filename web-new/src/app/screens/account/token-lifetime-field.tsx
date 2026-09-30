// READY BUT NOT MOUNTED. `POST /api/v1/me/tokens` takes only `name` (internal/api/me_self_service.go,
// createMyTokenRequest); the server sets the expiry itself to now + the effective `token_max_lifetime_days` setting
// (internal/api/token_lifetime.go, issueUserToken). And that setting is readable only with settings:read or
// org_settings:read. So neither a TTL to send nor a default and ceiling to show exist for a member. See README, "Token lifetime".
// When the API grows both, mount <TokenLifetimeField policy={...} /> in the create dialog and send `days`.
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
    <CreateEditField name="days" required>
      <FieldLabel>{lifetimeMessages.label}</FieldLabel>
      <NumberInput
        name="days"
        defaultValue={policy.defaultDays}
        min={1}
        {...(policy.ceilingDays !== null ? { max: policy.ceilingDays } : {})}
        unit={lifetimeMessages.unit}
      />
      <FieldDescription>{lifetimeMessages.helper(policy)}</FieldDescription>
    </CreateEditField>
  );
}
