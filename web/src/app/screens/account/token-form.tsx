import { useMemo, useRef, useState, type ReactNode } from "react";

import { Chip } from "@/components/chip-scoped-label";
import {
  CreateEditField,
  CreateEditPage,
  type CreateEditResult,
  type FormErrors,
  type NavigationBlocker,
} from "@/components/create-edit-form";
import { FieldDescription, FieldLabel } from "@/components/field";
import { FormLayoutLegend, FormLayoutSection } from "@/components/form-layout";
import { InlineAlert } from "@/components/inline-alert";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
} from "@/components/select";
import { TextInput } from "@/components/text-input";

import { APIError } from "../../lib/api";
import { useApiErrorCopy } from "../../lib/api-error-copy";
import type { CreateTokenInput } from "../../lib/queries/account";
import type { MyToken } from "../../lib/types-account";
import type { PermissionInfo } from "../../lib/types-roles";
import { groupCatalog } from "../roles/roles-model";
import { PermissionPicker } from "../roles/permission-picker";
import { useAccountMessages, useLifetimeMessages } from "./account.messages";
import {
  DEFAULT_PRESET,
  grantable,
  presetKeys,
  reconcile,
  type PresetId,
} from "./token-model";
import {
  lifetimeFromForm,
  lifetimeServerError,
  validateLifetime,
  type TokenLifetimePolicy,
} from "./token-lifetime";
import { TokenLifetimeField } from "./token-lifetime-field";
import { RegistryMultiSelect } from "./token-registries";
import { useTokenScopeMessages } from "./token-scope.messages";
import { useTokenMessages } from "./tokens.messages";

export interface TokenFormProps {
  /** Every permission the server knows, with which ones act on one registry. */
  catalog: readonly PermissionInfo[];
  /** What the person signed in holds themselves (me.permissions). */
  held: readonly string[];
  tenantId: string;
  tenantName: string;
  policy: TokenLifetimePolicy;
  /** The router's blocker: leaving the page with unsaved changes asks first. */
  navigationBlocker?: NavigationBlocker;
  onCreate: (input: CreateTokenInput) => Promise<MyToken>;
  /** Closed without creating. */
  onCancel: () => void;
  /** Created: the page closes and shows the secret once. */
  onCreated: (token: MyToken) => void;
  /** Copy for a token that isn't personal (a service principal's); each falls back to the personal token's. */
  copy?: TokenFormCopy;
  /** A refusal the caller explains itself, checked before the form's own; null leaves it to the form. */
  explainError?: (
    error: unknown,
  ) => { message: ReactNode; fields?: FormErrors } | null;
  /** Shown above the permission list. */
  note?: ReactNode;
}

export interface TokenFormCopy {
  nameHelp?: string;
  permissionsHelp?: string;
  nothingToGive?: string;
  /** Why the publish starting set is off when it would select nothing more than install and pull. */
  publishUnavailable?: string;
  /** False hides the note that choosing registries narrows the list (every permission offered acts on a registry). */
  registryNote?: boolean;
}

const isEscalation = (error: unknown): error is APIError =>
  error instanceof APIError &&
  error.status === 403 &&
  error.code === "permission_escalation";

/** Permission keys in code font, one per item, under the error that names them. */
export function KeyList({ keys }: { keys: readonly string[] }) {
  return (
    <ul className="m-0 mt-1 flex list-none flex-wrap gap-x-3 gap-y-1 p-0">
      {keys.map((k) => (
        <li key={k}>
          <code className="text-mono">{k}</code>
        </li>
      ))}
    </ul>
  );
}

/**
 * Create a personal token on a page of its own (CEF-01: this form has far more than five controls). The permissions
 * start from a least-privilege set the person can change; choosing registries narrows the list to permissions that act
 * on one registry. The secret is shown by the page that opens this one, once.
 */
export function TokenForm({
  catalog,
  held,
  tenantId,
  tenantName,
  policy,
  navigationBlocker,
  onCreate,
  onCancel,
  onCreated,
  copy,
  explainError,
  note,
}: TokenFormProps) {
  const t = useTokenMessages();
  const account = useAccountMessages();
  const lifetime = useLifetimeMessages();
  const scope = useTokenScopeMessages();
  const apiCopy = useApiErrorCopy();

  const heldSet = useMemo(() => new Set(held), [held]);
  const [preset, setPreset] = useState<PresetId>(DEFAULT_PRESET);
  const [selected, setSelected] = useState<ReadonlySet<string>>(() =>
    presetKeys(DEFAULT_PRESET, catalog, heldSet),
  );
  const [registryIds, setRegistryIds] = useState<readonly string[]>([]);
  /** Keys the server refused as above the caller's own permissions, until the next change. */
  const [escalated, setEscalated] = useState<readonly string[]>([]);

  const registryLimited = registryIds.length > 0;
  const offered = useMemo(
    () => grantable(catalog, heldSet, registryLimited),
    [catalog, heldSet, registryLimited],
  );
  const groups = useMemo(() => groupCatalog(offered), [offered]);
  const { kept, dropped } = reconcile(selected, offered);
  // Publish adds nothing when no publish permission can be given (a reader, or a reader-bounded principal).
  const canPublish = useMemo(
    () =>
      presetKeys("publish", catalog, heldSet).size >
      presetKeys("pull", catalog, heldSet).size,
    [catalog, heldSet],
  );

  const changeSelected = (next: Set<string>) => {
    setEscalated([]);
    setSelected(next);
  };
  const pickPreset = (id: PresetId | null) => {
    const next = id ?? DEFAULT_PRESET;
    setPreset(next);
    setEscalated([]);
    setSelected(presetKeys(next, catalog, heldSet));
  };

  // The page closes after the form has settled (its dirty flag is clear), so the leave-page guard stays quiet.
  const created = useRef<MyToken | null>(null);

  const submit = async (values: FormData): Promise<CreateEditResult> => {
    if (kept.length === 0) {
      return { ok: false, error: { message: t.noPermissions } };
    }
    setEscalated([]);
    try {
      const token = await onCreate({
        name: String(values.get("name") ?? "").trim(),
        permissions: kept,
        registryIds,
        ...lifetimeFromForm(values, policy),
      });
      created.current = token;
      return { ok: true, message: account.tokenCreated(token.name) };
    } catch (error) {
      const explained = explainError?.(error);
      if (explained) return { ok: false, error: explained };
      if (isEscalation(error)) {
        setEscalated(
          (error.details ?? [])
            .filter((d) => d.field === "permissions")
            .map((d) => d.message),
        );
        return { ok: false, error: { message: t.escalationSummary } };
      }
      const registryProblem =
        error instanceof APIError &&
        error.status === 422 &&
        (error.details ?? []).some((d) => d.field === "registry_ids");
      const fields = registryProblem
        ? { registries: t.registryRejected }
        : lifetimeServerError(error, lifetime);
      return {
        ok: false,
        error: {
          message: t.createFailed(apiCopy(error).reason),
          ...(fields ? { fields } : {}),
        },
      };
    }
  };

  return (
    <CreateEditPage
      container="page"
      mode={{ kind: "create" }}
      scope={<Chip>{account.createScope(tenantName)}</Chip>}
      fieldCount={6}
      submitLabel={t.submit}
      validate={(values) => ({
        ...(String(values.get("name") ?? "").trim() === ""
          ? { name: account.createNameRequired }
          : {}),
        ...validateLifetime(values, policy, lifetime),
      })}
      {...(navigationBlocker ? { navigationBlocker } : {})}
      onSubmit={submit}
      onCancel={onCancel}
      onSuccess={() => {
        if (created.current) onCreated(created.current);
      }}
    >
      <CreateEditField name="name" required>
        <FieldLabel>{account.createNameLabel}</FieldLabel>
        <TextInput name="name" autoComplete="off" inputMode="text" />
        <FieldDescription>
          {copy?.nameHelp ?? account.createNameDescription}
        </FieldDescription>
      </CreateEditField>

      <CreateEditField name="registries">
        <FieldLabel>{scope.registriesLabel}</FieldLabel>
        <RegistryMultiSelect
          name="registries"
          tenantId={tenantId}
          value={registryIds}
          onValueChange={(next) => {
            setEscalated([]);
            setRegistryIds(next);
          }}
        />
        <FieldDescription>{scope.registriesHelp}</FieldDescription>
      </CreateEditField>

      <TokenLifetimeField policy={policy} />

      <FormLayoutSection>
        <FormLayoutLegend className="mb-0">
          {t.permissionsLegend}
        </FormLayoutLegend>
        <p className="m-0 text-small text-fg-muted">
          {copy?.permissionsHelp ?? t.permissionsHelp}
        </p>
        {note}
        <CreateEditField name="startFrom">
          <FieldLabel>{t.startFromLabel}</FieldLabel>
          <Select
            value={preset}
            onValueChange={(v) => pickPreset(v as PresetId | null)}
          >
            <SelectTrigger />
            <SelectContent>
              <SelectItem value="pull">{t.presetPull}</SelectItem>
              <SelectItem value="publish" disabled={!canPublish}>
                {t.presetPublish}
              </SelectItem>
              <SelectItem value="none">{t.presetNone}</SelectItem>
            </SelectContent>
          </Select>
          <FieldDescription>
            {canPublish
              ? t.startFromHelp
              : `${t.startFromHelp} ${copy?.publishUnavailable ?? t.presetPublishUnavailable}`}
          </FieldDescription>
        </CreateEditField>
        <p data-slot="token-summary" className="m-0 text-small text-fg-muted">
          <span className="tabular-nums">
            {t.selectedSummary(kept.length, offered.length)}
          </span>
        </p>
        {registryLimited && copy?.registryNote !== false ? (
          <InlineAlert tone="info">{t.registryOnly}</InlineAlert>
        ) : null}
        {dropped.length > 0 ? (
          <InlineAlert tone="warning">
            {t.setAsideNote(dropped.length)}
            <KeyList keys={dropped} />
          </InlineAlert>
        ) : null}
        {escalated.length > 0 ? (
          <InlineAlert tone="error" insertion="dynamic">
            <strong>{t.escalationTitle}</strong>
            <p className="m-0">{t.escalationBody(escalated.length)}</p>
            <KeyList keys={escalated} />
          </InlineAlert>
        ) : null}
        {groups.length === 0 ? (
          <InlineAlert tone="info">
            {copy?.nothingToGive ?? t.nothingToGive}
          </InlineAlert>
        ) : (
          <PermissionPicker
            groups={groups}
            selected={selected}
            onChange={changeSelected}
          />
        )}
      </FormLayoutSection>
    </CreateEditPage>
  );
}
