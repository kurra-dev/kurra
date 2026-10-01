import { useMemo, useRef, useState } from "react";

import { Chip } from "@/components/chip-scoped-label";
import {
  CreateEditField,
  CreateEditPage,
  type CreateEditResult,
  type NavigationBlocker,
} from "@/components/create-edit-form";
import { FieldDescription, FieldLabel } from "@/components/field";
import { FormLayoutLegend, FormLayoutSection } from "@/components/form-layout";
import { InlineAlert } from "@/components/inline-alert";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
} from "@/components/select";
import { TextInput } from "@/components/text-input";

import { APIError } from "../../lib/api";
import type {
  PermissionInfo,
  RoleInput,
  RoleRecord,
} from "../../lib/types-roles";
import { PermissionPicker } from "./permission-picker";
import {
  NAME_MAX,
  diffPermissions,
  groupCatalog,
  sortRoles,
  validateName,
  writesWithoutRead,
} from "./roles-model";
import { rolesMessages as t } from "./roles.messages";

const BLANK = "__blank__";

export interface RoleFormProps {
  /** `new` creates (optionally from `template`); `edit` replaces `role`. */
  mode: "new" | "edit";
  role?: RoleRecord;
  /** The role the permissions start from when creating: a duplicate, or null for blank. */
  template: RoleRecord | null;
  roles: readonly RoleRecord[];
  catalog: readonly PermissionInfo[];
  /** What the person signed in holds themselves (me.permissions). */
  held: readonly string[];
  tenantName: string;
  /** The router's blocker: leaving the page with unsaved changes asks first. */
  navigationBlocker?: NavigationBlocker;
  onSave: (body: RoleInput) => Promise<RoleRecord>;
  /** Closed without saving. */
  onCancel: () => void;
  /** Saved: the form closes and the page selects the role. */
  onSaved: (role: RoleRecord) => void;
}

const reasonOf = (error: unknown) =>
  error instanceof APIError
    ? error.details?.length
      ? error.details.map((d) => d.message).join(" ")
      : error.message
    : error instanceof Error && error.message
      ? error.message
      : "Try again.";

const isEscalation = (error: unknown): error is APIError =>
  error instanceof APIError &&
  error.status === 403 &&
  error.code === "permission_escalation";

/** A 409 (name taken) or a 422 naming `name` belongs on the name field, in the client's own wording. */
function nameField(error: unknown): Record<string, string> | undefined {
  if (!(error instanceof APIError)) return undefined;
  if (
    error.status === 409 &&
    (error.details ?? []).some((d) => d.field === "name")
  )
    return { name: t.nameTaken };
  if (error.status === 409 && !error.details) return { name: t.nameTaken };
  if (error.status === 422) {
    const d = error.details?.find((x) => x.field === "name");
    if (d)
      return {
        name: /at most/.test(d.message)
          ? t.nameTooLong(NAME_MAX)
          : t.nameRequired,
      };
  }
  return undefined;
}

/**
 * Create, duplicate and edit a custom role on a page of its own (CEF-01, DRW-10: this form has far more than five controls).
 * The name and description are fields; the permissions are a grouped, filterable picker whose changes are summarised
 * against the saved role (edit) or the role it started from (create).
 */
export function RoleForm({
  mode,
  role,
  template,
  roles,
  catalog,
  held,
  tenantName,
  navigationBlocker,
  onSave,
  onCancel,
  onSaved,
}: RoleFormProps) {
  const groups = useMemo(() => groupCatalog(catalog), [catalog]);
  const assignable = useMemo(
    () => new Set(groups.flatMap((g) => g.items.map((i) => i.key))),
    [groups],
  );
  const permissionsOf = (r: RoleRecord | null | undefined) =>
    new Set((r?.permissions ?? []).filter((k) => assignable.has(k)));

  const [templateId, setTemplateId] = useState<string>(template?.id ?? BLANK);
  const [base, setBase] = useState<ReadonlySet<string>>(() =>
    mode === "edit" ? permissionsOf(role) : permissionsOf(template),
  );
  const [selected, setSelected] = useState<ReadonlySet<string>>(base);
  /** Keys the server refused as above the caller's own permissions (403 permission_escalation), until the next change. */
  const [escalated, setEscalated] = useState<readonly string[]>([]);
  const changeSelected = (next: Set<string>) => {
    setEscalated([]);
    setSelected(next);
  };

  const baseName =
    mode === "edit"
      ? null
      : templateId === BLANK
        ? null
        : (roles.find((r) => r.id === templateId)?.name ?? null);
  const diff = diffPermissions(base, selected);
  const heldSet = useMemo(() => new Set(held), [held]);
  const notHeld = useMemo(
    () => new Set([...assignable].filter((k) => !heldSet.has(k))),
    [assignable, heldSet],
  );
  const beyond = [...selected].filter((k) => notHeld.has(k)).sort();
  const lacksRead = writesWithoutRead(selected, catalog);
  const { system, custom } = sortRoles(roles);

  const pickTemplate = (id: string | null) => {
    const next = id ?? BLANK;
    setTemplateId(next);
    const from = roles.find((r) => r.id === next);
    const keys = permissionsOf(from);
    setBase(keys);
    setEscalated([]);
    setSelected(keys);
  };

  // The page closes after the form has settled (its dirty flag is clear), so the leave-page guard stays quiet.
  const saved = useRef<RoleRecord | null>(null);

  const submit = async (values: FormData): Promise<CreateEditResult> => {
    const name = String(values.get("name") ?? "").trim();
    const description = String(values.get("description") ?? "").trim();
    const body: RoleInput = {
      name,
      ...(description ? { description } : {}),
      permissions: [...selected].filter((k) => assignable.has(k)).sort(),
    };
    setEscalated([]);
    try {
      const result = await onSave(body);
      saved.current = result;
      return {
        ok: true,
        message:
          mode === "edit"
            ? t.saved_toast(result.name)
            : t.created_toast(result.name),
      };
    } catch (error) {
      if (isEscalation(error)) {
        const keys = (error.details ?? [])
          .filter((d) => d.field === "permissions")
          .map((d) => d.message);
        setEscalated(keys);
        return { ok: false, error: { message: t.escalationSummary } };
      }
      return {
        ok: false,
        error: {
          message: t.saveFailed(reasonOf(error)),
          fields: nameField(error),
        },
      };
    }
  };

  return (
    <CreateEditPage
      container="page"
      mode={{ kind: mode === "edit" ? "edit" : "create" }}
      scope={<Chip>{t.formScope(tenantName)}</Chip>}
      fieldCount={6}
      submitLabel={mode === "edit" ? t.submitSave : t.submitCreate}
      validate={(values) => {
        const problem = validateName(
          String(values.get("name") ?? ""),
          roles,
          role?.id,
        );
        if (!problem) return {};
        return {
          name:
            problem === "required"
              ? t.nameRequired
              : problem === "too-long"
                ? t.nameTooLong(NAME_MAX)
                : t.nameTaken,
        };
      }}
      {...(navigationBlocker ? { navigationBlocker } : {})}
      onSubmit={submit}
      onCancel={onCancel}
      onSuccess={() => {
        if (saved.current) onSaved(saved.current);
      }}
    >
      <CreateEditField name="name" required>
        <FieldLabel>{t.nameLabel}</FieldLabel>
        <TextInput
          name="name"
          autoComplete="off"
          inputMode="text"
          defaultValue={role?.name ?? ""}
        />
        <FieldDescription>{t.nameDescription}</FieldDescription>
      </CreateEditField>
      <CreateEditField name="description">
        <FieldLabel>{t.descriptionLabel}</FieldLabel>
        <TextInput
          name="description"
          autoComplete="off"
          inputMode="text"
          defaultValue={role?.description ?? template?.description ?? ""}
        />
        <FieldDescription>{t.descriptionHelp}</FieldDescription>
      </CreateEditField>
      {mode === "new" ? (
        <CreateEditField name="startFrom">
          <FieldLabel>{t.startFromLabel}</FieldLabel>
          <Select value={templateId} onValueChange={pickTemplate}>
            <SelectTrigger />
            <SelectContent>
              <SelectItem value={BLANK}>{t.startFromBlank}</SelectItem>
              <SelectGroup label={t.startFromSystem}>
                {system.map((r) => (
                  <SelectItem key={r.id} value={r.id}>
                    {r.name}
                  </SelectItem>
                ))}
              </SelectGroup>
              {custom.length > 0 ? (
                <SelectGroup label={t.startFromCustom}>
                  {custom.map((r) => (
                    <SelectItem key={r.id} value={r.id}>
                      {r.name}
                    </SelectItem>
                  ))}
                </SelectGroup>
              ) : null}
            </SelectContent>
          </Select>
          <FieldDescription>{t.startFromHelp}</FieldDescription>
        </CreateEditField>
      ) : null}

      <FormLayoutSection>
        <FormLayoutLegend className="mb-0">{t.pickerLegend}</FormLayoutLegend>
        <p data-slot="role-diff" className="m-0 text-small text-fg-muted">
          <span className="tabular-nums">
            {t.selectedSummary(selected.size, assignable.size)}
          </span>
          {" · "}
          {baseName
            ? t.diffAgainstTemplate(baseName)
            : mode === "edit"
              ? t.diffAgainstSaved
              : null}
          {diff.added.length + diff.removed.length === 0
            ? baseName || mode === "edit"
              ? ` ${t.diffNone}`
              : ""
            : `: ${[
                diff.added.length ? t.diffAdded(diff.added.length) : null,
                diff.removed.length ? t.diffRemoved(diff.removed.length) : null,
              ]
                .filter(Boolean)
                .join(", ")}`}
        </p>
        {lacksRead.length > 0 ? (
          <InlineAlert tone="warning">
            {t.writeWithoutRead(lacksRead)}
          </InlineAlert>
        ) : null}
        {beyond.length > 0 ? (
          <InlineAlert tone="warning">{t.beyondYours(beyond)}</InlineAlert>
        ) : null}
        {escalated.length > 0 ? (
          <InlineAlert tone="error" insertion="dynamic">
            <strong>{t.escalationTitle}.</strong> {t.escalationBody(escalated)}
          </InlineAlert>
        ) : null}
        <PermissionPicker
          groups={groups}
          selected={selected}
          onChange={changeSelected}
          notHeld={notHeld}
        />
      </FormLayoutSection>
    </CreateEditPage>
  );
}
