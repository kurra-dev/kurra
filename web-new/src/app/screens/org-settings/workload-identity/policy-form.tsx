import { useMemo, useRef, useState, type ReactNode } from "react";

import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
import {
  CreateEditField,
  CreateEditPage,
  type CreateEditResult,
  type FormErrors,
} from "@/components/create-edit-form";
import {
  Drawer,
  DrawerBody,
  DrawerContent,
  DrawerDescription,
  DrawerHeader,
  DrawerTitle,
} from "@/components/drawer";
import { FieldDescription, FieldLabel } from "@/components/field";
import { FormLayoutLegend, FormLayoutSection } from "@/components/form-layout";
import { InlineAlert } from "@/components/inline-alert";
import { Spinner } from "@/components/loading-indicator";
import { Radio, RadioGroup } from "@/components/radio";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
} from "@/components/select";
import { TextInput } from "@/components/text-input";

import { useApiErrorCopy } from "../../../lib/api-error-copy";
import {
  useCreateTrustPolicy,
  usePrincipalChoices,
  useUpdateTrustPolicy,
} from "../../../lib/queries/workload-identity";
import {
  usePermissionCatalog,
  useTenantRoles,
} from "../../../lib/queries/roles";
import type {
  PolicyRegistryScope,
  TrustPolicy,
  WorkloadProvider,
} from "../../../lib/types-workload-identity";
import { KeyList } from "../../account/token-form";
import { RegistryMultiSelect } from "../../account/token-registries";
import {
  DEFAULT_PRESET,
  grantable,
  presetKeys,
  reconcile,
  type PresetId,
} from "../../account/token-model";
import { PermissionPicker } from "../../roles/permission-picker";
import { groupCatalog } from "../../roles/roles-model";
import {
  mintCatalog,
  roleRegistryKeys,
} from "../../service-principals/service-principals-model";
import {
  createInput,
  draftOf,
  draftProblems,
  patternKind,
  policyRefusal,
  updateInput,
  type PolicyDraft,
  type PolicyRefusal,
} from "./workload-identity-model";
import {
  useWorkloadIdentityMessages,
  type WorkloadIdentityMessages,
} from "./workload-identity.messages";

export interface PolicyFormProps {
  /** `new` adds; `edit` changes `policy`. */
  mode: "new" | "edit";
  policy?: TrustPolicy;
  orgId: string;
  /** The tenant the person is working in: the only one a policy can be added to or changed from. */
  tenant: { id: string; name: string };
  /** What the person signed in holds themselves (me.permissions). */
  held: readonly string[];
  providers: readonly WorkloadProvider[];
  onClose: () => void;
  /** Saved: the form closes. */
  onSaved: (policy: TrustPolicy) => void;
}

// Server field names to the form's.
const FORM_FIELD: Record<string, string> = {
  service_principal_id: "principal",
  registry_ids: "registries",
  registry_scope: "registries",
  repository_id: "repositoryId",
  repository_owner_id: "ownerId",
};

/** The pattern hint under a repository or ref field, as the person types. */
function patternHint(value: string, t: WorkloadIdentityMessages): string {
  const kind = patternKind(value);
  return kind === "any"
    ? t.patternAny
    : kind === "exact"
      ? t.patternExact
      : t.patternWildcard;
}

/** Loads what the form offers (the tenant's service principals and the permission catalog), then draws it. */
export function PolicyForm(props: PolicyFormProps) {
  const t = useWorkloadIdentityMessages();
  const apiCopy = useApiErrorCopy();
  const principals = usePrincipalChoices(props.tenant.id, true);
  const catalog = usePermissionCatalog(true);
  const roles = useTenantRoles(
    props.tenant.id,
    props.held.includes("roles:read"),
  );
  const title = props.mode === "new" ? t.addTitle : t.editTitle;
  const failed = principals.isError
    ? principals
    : catalog.isError
      ? catalog
      : null;
  if (failed || !principals.data || !catalog.data || roles.isLoading) {
    return (
      <Drawer
        open
        onOpenChange={(open) => {
          if (!open) props.onClose();
        }}
      >
        <DrawerContent data-slot="policy-form-loading">
          <DrawerHeader scope={<Chip>{t.scope(props.tenant.name)}</Chip>}>
            <DrawerTitle>{title}</DrawerTitle>
            <DrawerDescription>
              {props.mode === "new" ? t.addDescription : t.editDescription}
            </DrawerDescription>
          </DrawerHeader>
          <DrawerBody>
            {failed ? (
              <InlineAlert tone="error" insertion="dynamic">
                <strong>{t.principalsLoadFailed}</strong>{" "}
                <span>{apiCopy(failed.error).reason}</span>{" "}
                <Button
                  onClick={() => {
                    void principals.refetch();
                    void catalog.refetch();
                  }}
                >
                  {t.retry}
                </Button>
              </InlineAlert>
            ) : (
              <div className="flex min-h-40 items-center justify-center">
                <Spinner label={t.formLoading} />
              </div>
            )}
          </DrawerBody>
        </DrawerContent>
      </Drawer>
    );
  }
  return (
    <PolicyFormBody
      {...props}
      principals={principals.data}
      catalog={catalog.data}
      roles={roles.data}
    />
  );
}

type Loaded = PolicyFormProps & {
  principals: NonNullable<ReturnType<typeof usePrincipalChoices>["data"]>;
  catalog: NonNullable<ReturnType<typeof usePermissionCatalog>["data"]>;
  roles: ReturnType<typeof useTenantRoles>["data"];
};

function PolicyFormBody({
  mode,
  policy,
  orgId,
  tenant,
  held,
  providers,
  principals,
  catalog,
  roles,
  onClose,
  onSaved,
}: Loaded) {
  const t = useWorkloadIdentityMessages();
  const apiCopy = useApiErrorCopy();
  const create = useCreateTrustPolicy(orgId);
  const update = useUpdateTrustPolicy(orgId);
  const heldSet = useMemo(() => new Set(held), [held]);

  const initial: PolicyDraft = policy
    ? draftOf(policy)
    : {
        provider: providers.length === 1 ? providers[0]!.id : "",
        repository: "",
        ref: "",
        environment: "",
        servicePrincipalId: "",
        permissions: [],
        registryScope: "all",
        registryIds: [],
        repositoryId: "",
        repositoryOwnerId: "",
      };
  const [provider, setProvider] = useState(initial.provider);
  const [repository, setRepository] = useState(initial.repository);
  const [ref, setRef] = useState(initial.ref);
  const [environment, setEnvironment] = useState(initial.environment);
  const [repositoryId, setRepositoryId] = useState(initial.repositoryId);
  const [ownerId, setOwnerId] = useState(initial.repositoryOwnerId);
  const [principalId, setPrincipalId] = useState(initial.servicePrincipalId);
  const [scope, setScope] = useState<PolicyRegistryScope>(
    initial.registryScope,
  );
  const [registryIds, setRegistryIds] = useState<readonly string[]>(
    initial.registryIds,
  );
  const [preset, setPreset] = useState<PresetId>(DEFAULT_PRESET);
  const [selected, setSelected] = useState<ReadonlySet<string>>(
    new Set(initial.permissions),
  );
  // Until the person changes the permissions themselves, a different service principal re-applies the starting set.
  const touched = useRef(mode === "edit");
  const [escalated, setEscalated] = useState<readonly string[]>([]);
  const [problem, setProblem] = useState<PolicyRefusal | null>(null);

  const info = providers.find((p) => p.id === provider);
  const sp = principals.find((p) => p.id === principalId);
  const base = useMemo(
    () =>
      sp ? mintCatalog(catalog, roleRegistryKeys(sp.role, roles, catalog)) : [],
    [sp, catalog, roles],
  );
  const roleKnown = !sp || roleRegistryKeys(sp.role, roles, catalog) !== null;
  const offered = useMemo(
    () => grantable(base, heldSet, false),
    [base, heldSet],
  );
  const groups = useMemo(() => groupCatalog(offered), [offered]);
  const { kept, dropped } = reconcile(selected, offered);
  const canPublish = useMemo(
    () =>
      presetKeys("publish", base, heldSet).size >
      presetKeys("pull", base, heldSet).size,
    [base, heldSet],
  );

  const pickPrincipal = (id: string | null) => {
    const next = id ?? "";
    setPrincipalId(next);
    setProblem(null);
    if (!touched.current) {
      const chosen = principals.find((p) => p.id === next);
      const keys = chosen
        ? mintCatalog(catalog, roleRegistryKeys(chosen.role, roles, catalog))
        : [];
      setSelected(presetKeys(preset, keys, heldSet));
    }
  };
  const changeSelected = (next: Set<string>) => {
    touched.current = true;
    setEscalated([]);
    setProblem(null);
    setSelected(next);
  };
  const pickPreset = (id: PresetId | null) => {
    const next = id ?? DEFAULT_PRESET;
    setPreset(next);
    touched.current = false;
    setEscalated([]);
    setSelected(presetKeys(next, base, heldSet));
  };

  const draft = (): PolicyDraft => ({
    provider,
    repository,
    ref,
    environment,
    servicePrincipalId: principalId,
    permissions: kept,
    registryScope: scope,
    registryIds,
    repositoryId,
    repositoryOwnerId: ownerId,
  });
  const needs = {
    environment: info?.environment != null,
    ids: info?.immutable_ids === true,
  };

  const validate = (): FormErrors => {
    const out: Record<string, ReactNode> = {};
    if (!provider) out.provider = t.providerRequired;
    for (const [field, p] of Object.entries(draftProblems(draft(), needs))) {
      if (field === "permissions") continue;
      out[FORM_FIELD[field] ?? field] = t.problem(p);
    }
    return out;
  };

  const saved = useRef<TrustPolicy | null>(null);

  const submit = async (): Promise<CreateEditResult> => {
    setProblem(null);
    setEscalated([]);
    const current = draft();
    if (kept.length === 0)
      return {
        ok: false,
        error: { message: t.problem("permissions-required") },
      };
    try {
      let result: TrustPolicy;
      if (mode === "new") {
        result = await create.mutateAsync(createInput(current, tenant.id));
      } else {
        const body = updateInput(policy!, current);
        if (Object.keys(body).length === 0)
          return { ok: false, error: { message: t.noChanges } };
        result = await update.mutateAsync({ id: policy!.id, body });
      }
      saved.current = result;
      return {
        ok: true,
        message:
          mode === "new"
            ? t.added(result.repository)
            : t.saved(result.repository),
      };
    } catch (error) {
      return explain(error, t, apiCopy, setEscalated, setProblem);
    }
  };

  return (
    <CreateEditPage
      container="drawer"
      mode={{ kind: mode === "new" ? "create" : "edit" }}
      title={mode === "new" ? t.addTitle : t.editTitle}
      description={mode === "new" ? t.addDescription : t.editDescription}
      scope={<Chip>{t.scope(tenant.name)}</Chip>}
      fieldCount={9}
      submitLabel={mode === "new" ? t.submitAdd : t.submitSave}
      validate={validate}
      onSubmit={submit}
      onCancel={onClose}
      onSuccess={() => {
        if (saved.current) onSaved(saved.current);
      }}
    >
      <CreateEditField name="provider" required>
        <FieldLabel>{t.providerLabel}</FieldLabel>
        <Select
          name="provider"
          value={provider}
          disabled={mode === "edit"}
          onValueChange={(v) => {
            setProvider(v ?? "");
            setEnvironment("");
            setRepositoryId("");
            setOwnerId("");
          }}
        >
          <SelectTrigger placeholder={t.providerPlaceholder} />
          <SelectContent>
            {providers.map((p) => (
              <SelectItem key={p.id} value={p.id}>
                {p.display_name}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <FieldDescription>
          {mode === "edit"
            ? t.providerFixed
            : info
              ? t.providerHelp(info.issuer)
              : t.repositoryHelpNoProvider}
        </FieldDescription>
      </CreateEditField>

      <CreateEditField name="repository" required>
        <FieldLabel>
          {info?.repository.label ?? t.condition("repository")}
        </FieldLabel>
        <TextInput
          name="repository"
          autoComplete="off"
          inputMode="text"
          spellCheck={false}
          placeholder={info?.repository.example ?? ""}
          value={repository}
          onValueChange={setRepository}
        />
        <FieldDescription>
          {info
            ? `${t.repositoryHelp(info.repository.claim, info.repository.example)} ${patternHint(repository, t)}`
            : t.repositoryHelpNoProvider}
        </FieldDescription>
      </CreateEditField>

      <CreateEditField name="ref" optional>
        <FieldLabel>
          {t.refLabel(info?.ref.label ?? t.condition("ref"))}
        </FieldLabel>
        <TextInput
          name="ref"
          autoComplete="off"
          inputMode="text"
          spellCheck={false}
          placeholder={info?.ref.example ?? ""}
          value={ref}
          onValueChange={setRef}
        />
        <FieldDescription>
          {info
            ? `${t.refHelp(info.ref.claim, info.ref.example)} ${patternHint(ref, t)}`
            : t.repositoryHelpNoProvider}
        </FieldDescription>
      </CreateEditField>

      {info?.environment ? (
        <CreateEditField name="environment" optional>
          <FieldLabel>{t.environmentLabel(info.environment.label)}</FieldLabel>
          <TextInput
            name="environment"
            autoComplete="off"
            inputMode="text"
            spellCheck={false}
            placeholder={info.environment.example}
            value={environment}
            onValueChange={setEnvironment}
          />
          <FieldDescription>
            {t.environmentHelp(
              info.environment.claim,
              info.environment.example,
            )}
          </FieldDescription>
        </CreateEditField>
      ) : null}

      {info?.immutable_ids ? (
        <>
          <CreateEditField name="repositoryId" optional>
            <FieldLabel>{t.repositoryIdLabel}</FieldLabel>
            <TextInput
              name="repositoryId"
              autoComplete="off"
              inputMode="numeric"
              value={repositoryId}
              onValueChange={setRepositoryId}
            />
          </CreateEditField>
          <CreateEditField name="ownerId" optional>
            <FieldLabel>{t.ownerIdLabel}</FieldLabel>
            <TextInput
              name="ownerId"
              autoComplete="off"
              inputMode="numeric"
              value={ownerId}
              onValueChange={setOwnerId}
            />
            <FieldDescription>
              {mode === "edit" ? t.idsHelpEdit : t.idsHelp}
            </FieldDescription>
          </CreateEditField>
        </>
      ) : null}

      <CreateEditField name="tenant" readOnly>
        <FieldLabel>{t.tenantLabel}</FieldLabel>
        <TextInput
          autoComplete="off"
          readOnly
          value={tenant.name}
          aria-label={t.tenantLabel}
        />
        <FieldDescription>{t.tenantHelp(tenant.name)}</FieldDescription>
      </CreateEditField>

      <CreateEditField name="principal" required>
        <FieldLabel>{t.principalLabel}</FieldLabel>
        <Select
          name="principal"
          value={principalId}
          onValueChange={pickPrincipal}
        >
          <SelectTrigger placeholder={t.principalPlaceholder} />
          <SelectContent>
            {principals.map((p) => (
              <SelectItem key={p.id} value={p.id} disabled={p.disabled}>
                {p.disabled
                  ? t.principalDisabled(p.name)
                  : t.principalOption(p.name, p.role)}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <FieldDescription>
          {principals.length === 0 ? t.principalsEmpty : t.principalHelp}
        </FieldDescription>
      </CreateEditField>

      <FormLayoutSection>
        <FormLayoutLegend className="mb-0">
          {t.registriesLabel}
        </FormLayoutLegend>
        <RadioGroup
          name="registryScope"
          aria-label={t.registriesLabel}
          value={scope}
          onValueChange={(v) => {
            setScope(v === "selected" ? "selected" : "all");
            setProblem(null);
          }}
        >
          <Radio value="all" description={t.scopeAllHelp}>
            {t.scopeAll}
          </Radio>
          <Radio value="selected" description={t.scopeSelectedHelp}>
            {t.scopeSelected}
          </Radio>
        </RadioGroup>
        {scope === "selected" ? (
          <CreateEditField name="registries" required>
            <FieldLabel>{t.chooseRegistries}</FieldLabel>
            <RegistryMultiSelect
              name="registries"
              tenantId={tenant.id}
              value={registryIds}
              onValueChange={(next) => {
                setRegistryIds(next);
                setProblem(null);
              }}
            />
          </CreateEditField>
        ) : null}
      </FormLayoutSection>

      <FormLayoutSection>
        <FormLayoutLegend className="mb-0">
          {t.permissionsLegend}
        </FormLayoutLegend>
        <p className="m-0 text-small text-fg-muted">{t.permissionsHelp}</p>
        {sp && !roleKnown ? (
          <InlineAlert tone="info">{t.roleUnknown}</InlineAlert>
        ) : null}
        {!sp ? (
          <InlineAlert tone="info">{t.permissionsNeedPrincipal}</InlineAlert>
        ) : (
          <>
            <RadioGroup
              name="startFrom"
              aria-label={t.startFrom}
              value={preset}
              onValueChange={(v) => pickPreset(v as PresetId | null)}
            >
              <Radio value="pull">{t.presetPull}</Radio>
              <Radio
                value="publish"
                {...(canPublish
                  ? {}
                  : { unavailable: { reason: t.presetPublishUnavailable } })}
              >
                {t.presetPublish}
              </Radio>
              <Radio value="none">{t.presetNone}</Radio>
            </RadioGroup>
            <p
              data-slot="policy-permission-summary"
              className="m-0 text-small text-fg-muted"
            >
              <span className="tabular-nums">
                {t.selectedSummary(kept.length, offered.length)}
              </span>
            </p>
            {dropped.length > 0 ? (
              <InlineAlert tone="warning">
                {t.setAside(dropped.length)}
                <KeyList keys={dropped} />
              </InlineAlert>
            ) : null}
            {problem?.kind === "escalation" && escalated.length > 0 ? (
              <InlineAlert tone="error" insertion="dynamic">
                <strong>{t.escalationTitle}</strong>
                <p className="m-0">{t.escalationBody(escalated.length)}</p>
                <KeyList keys={escalated} />
              </InlineAlert>
            ) : null}
            {problem?.kind === "outside-role" ? (
              <InlineAlert tone="error" insertion="dynamic">
                <strong>{t.outsideRoleTitle}</strong>
                <p className="m-0">{t.outsideRoleBody(problem.keys.length)}</p>
                <KeyList keys={problem.keys} />
              </InlineAlert>
            ) : null}
            {problem?.kind === "not-registry" ? (
              <InlineAlert tone="error" insertion="dynamic">
                <p className="m-0">{t.notRegistryBody(problem.keys.length)}</p>
                <KeyList keys={problem.keys} />
              </InlineAlert>
            ) : null}
            {groups.length === 0 ? (
              <InlineAlert tone="info">
                {t.permissionsNeedPrincipal}
              </InlineAlert>
            ) : (
              <PermissionPicker
                groups={groups}
                selected={selected}
                onChange={changeSelected}
              />
            )}
          </>
        )}
      </FormLayoutSection>
    </CreateEditPage>
  );
}

/** A refused save as the form shows it: on its field when it names one, else as the form's own message. */
function explain(
  error: unknown,
  t: WorkloadIdentityMessages,
  apiCopy: ReturnType<typeof useApiErrorCopy>,
  setEscalated: (keys: readonly string[]) => void,
  setProblem: (p: PolicyRefusal | null) => void,
): CreateEditResult {
  const refusal = policyRefusal(error);
  const failed = (
    message: ReactNode,
    fields?: FormErrors,
  ): CreateEditResult => ({
    ok: false,
    error: { message, ...(fields ? { fields } : {}) },
  });
  setProblem(refusal);
  switch (refusal?.kind) {
    case "escalation":
      setEscalated(refusal.keys);
      return failed(
        t.escalationTitle,
        refusal.registries ? { registries: t.escalationRegistries } : undefined,
      );
    case "outside-role":
      return failed(t.outsideRoleTitle);
    case "not-registry":
      return failed(t.notRegistryBody(refusal.keys.length));
    case "conflict":
      return failed(t.conflict);
    case "wrong-tenant":
      return failed(t.wrongTenant);
    case "forbidden":
      return failed(t.forbidden);
    case "gone":
      return failed(t.gone);
    case "licensed":
      return failed(apiCopy(error).reason);
    case "fields": {
      const fields: Record<string, ReactNode> = {};
      for (const [field, message] of Object.entries(refusal.fields))
        fields[FORM_FIELD[field] ?? field] = message;
      return failed(t.saveFailed(apiCopy(error).reason), fields);
    }
    default:
      return failed(t.saveFailed(apiCopy(error).reason));
  }
}
