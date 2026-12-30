import { useEffect, useRef, useState, type ReactNode } from "react";

import { Chip } from "@/components/chip-scoped-label";
import {
  CreateEditField,
  CreateEditPage,
  type CreateEditResult,
  type FormErrors,
  type NavigationBlocker,
} from "@/components/create-edit-form";
import { FieldDescription, FieldLabel } from "@/components/field";
import { InlineAlert } from "@/components/inline-alert";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
} from "@/components/select";
import { SecretInput } from "@/components/secret-input";
import { Switch } from "@/components/switch";
import { TextInput } from "@/components/text-input";

import { APIError } from "../../lib/api";
import { useApiErrorCopy } from "../../lib/api-error-copy";
import { useSetBucket, type GCPDraft } from "../../lib/queries/storage";
import type {
  BucketAuthMode,
  SetBucketInput,
  TenantBucket,
} from "../../lib/types-storage";
import {
  publicEndpointUsesHttp,
  validateEndpoint,
  validatePublicEndpoint,
  validateRoleArn,
  validateServiceAccount,
} from "./storage-model";
import { useStorageMessages, type StorageMessages } from "./storage.messages";

const text = (v: FormDataEntryValue | null) => (typeof v === "string" ? v : "");

/** The form controls the server names in a 422, by the name the form gives them. */
const SERVER_FIELDS = new Set([
  "auth_mode",
  "bucket",
  "region",
  "role_arn",
  "endpoint",
  "public_endpoint",
  "access_key_id",
  "secret_access_key",
  "service_account",
]);

/**
 * A server refusal on the control it names, in the server's own words (these are specific rules, such as the public endpoint's, and
 * are English only). A 409 is the server's sentence, shown unchanged at the top: another tenant uses the bucket, the name can't
 * change once there is content, or the new settings don't reach this tenant's bucket.
 */
function serverError(
  error: unknown,
  t: StorageMessages,
  reasonOf: (error: unknown) => string,
): { message: ReactNode; fields?: FormErrors } {
  if (error instanceof APIError && error.status === 409)
    return { message: error.message };
  if (error instanceof APIError && error.status === 422 && error.details) {
    const fields: Record<string, ReactNode> = {};
    for (const d of error.details)
      if (SERVER_FIELDS.has(d.field)) fields[d.field] = d.message;
    return {
      message: t.saveFailed(reasonOf(error)),
      ...(Object.keys(fields).length ? { fields } : {}),
    };
  }
  return { message: t.saveFailed(reasonOf(error)) };
}

export interface StorageFormProps {
  /** The saved configuration; null while the tenant has none. */
  bucket: TenantBucket | null;
  tenantId: string;
  tenantName: string;
  /** bucket:write. Without it the form is shown but nothing can be saved. */
  canWrite: boolean;
  navigationBlocker?: NavigationBlocker | undefined;
  /** After a save, with what the server stored. */
  onSaved: (bucket: TenantBucket) => void;
  /**
   * While a saved static bucket that holds content is being switched to a role: the role ARN in the form, trimmed. Null
   * otherwise. The page shows the policies to apply before the save.
   */
  onRoleSwitch?: ((roleArn: string | null) => void) | undefined;
  /** While a Google service account is chosen: the bucket and service account in the form, trimmed. Null otherwise. */
  onGCPDraft?: ((draft: GCPDraft | null) => void) | undefined;
}

/**
 * The tenant's object storage: which bucket, how kurra signs in, and the addresses it and clients use. Seven or eight
 * controls, so it is a page (CEF-01). The secret access key is write-only: it is never shown, and a save needs it again.
 */
export function StorageForm({
  bucket,
  tenantId,
  tenantName,
  canWrite,
  navigationBlocker,
  onSaved,
  onRoleSwitch,
  onGCPDraft,
}: StorageFormProps) {
  const t = useStorageMessages();
  const describe = useApiErrorCopy();
  const save = useSetBucket(tenantId);
  const [mode, setMode] = useState<BucketAuthMode>(
    bucket?.auth_mode ?? "assume_role",
  );
  const [publicEndpoint, setPublicEndpoint] = useState(
    bucket?.public_endpoint ?? "",
  );
  const [roleArn, setRoleArn] = useState(bucket?.role_arn ?? "");
  const [bucketName, setBucketName] = useState(bucket?.bucket ?? "");
  const [serviceAccount, setServiceAccount] = useState(
    bucket?.service_account ?? "",
  );
  // A fresh form after a save or a cancel: it drops what was typed, the secret included.
  const [formKey, setFormKey] = useState(0);
  // The fields take their values from the saved configuration when they mount, so a change to it (the save just made
  // reaching this component after the form was reset) mounts them again.
  const savedKey = bucket
    ? [
        bucket.bucket,
        bucket.region,
        bucket.auth_mode,
        bucket.endpoint,
        bucket.public_endpoint,
        bucket.role_arn,
        bucket.access_key_id,
        bucket.force_path_style,
        bucket.service_account,
        bucket.has_content,
      ].join("|")
    : "none";
  const saved = useRef<TenantBucket | null>(null);
  const locked = !canWrite;
  const static_ = mode === "static";
  const gcp = mode === "gcp_service_account";
  const hasContent = bucket?.has_content === true;
  const count = gcp ? 3 : static_ ? 8 : 7;
  // The server checks the bucket through the role before it saves this switch, so the role's policies come first.
  const switching =
    bucket?.auth_mode === "static" && hasContent && mode === "assume_role";
  const switchRole = switching ? roleArn.trim() : null;
  useEffect(() => {
    onRoleSwitch?.(switchRole);
  }, [onRoleSwitch, switchRole]);
  const draftBucket = gcp ? bucketName.trim() : null;
  const draftAccount = serviceAccount.trim();
  useEffect(() => {
    onGCPDraft?.(
      draftBucket === null
        ? null
        : { bucket: draftBucket, serviceAccount: draftAccount },
    );
  }, [onGCPDraft, draftBucket, draftAccount]);

  const validate = (values: FormData): FormErrors => {
    const errors: Record<string, ReactNode> = {};
    if (!text(values.get("bucket")).trim()) errors.bucket = t.bucketRequired;
    if (gcp) {
      if (!validateServiceAccount(text(values.get("service_account"))))
        errors.service_account = t.serviceAccountInvalid;
      return errors;
    }
    if (!text(values.get("region")).trim()) errors.region = t.regionRequired;
    if (!static_) {
      if (!validateRoleArn(text(values.get("role_arn"))))
        errors.role_arn = t.roleArnInvalid;
    } else {
      if (!text(values.get("access_key_id")).trim())
        errors.access_key_id = t.accessKeyIdRequired;
      if (!text(values.get("secret_access_key")))
        errors.secret_access_key = bucket
          ? t.secretRequiredAgain
          : t.secretRequired;
    }
    if (validateEndpoint(text(values.get("endpoint"))))
      errors.endpoint = t.endpointInvalid;
    const problem = validatePublicEndpoint(text(values.get("public_endpoint")));
    if (problem) errors.public_endpoint = t.publicEndpointProblem(problem);
    return errors;
  };

  const onSubmit = async (values: FormData): Promise<CreateEditResult> => {
    const endpoint = text(values.get("endpoint")).trim();
    const publicValue = text(values.get("public_endpoint")).trim();
    const input: SetBucketInput = gcp
      ? {
          bucket: text(values.get("bucket")).trim(),
          region: "",
          auth_mode: mode,
          service_account: text(values.get("service_account")).trim(),
        }
      : {
          bucket: text(values.get("bucket")).trim(),
          region: text(values.get("region")).trim(),
          auth_mode: mode,
          ...(endpoint ? { endpoint } : {}),
          ...(publicValue ? { public_endpoint: publicValue } : {}),
          ...(values.get("force_path_style") === "on"
            ? { force_path_style: true }
            : {}),
          ...(static_
            ? {
                access_key_id: text(values.get("access_key_id")).trim(),
                secret_access_key: text(values.get("secret_access_key")),
                // An organization owner's approval of a private address stays as it was.
                ...(bucket?.allow_private_endpoint
                  ? { allow_private_endpoint: true }
                  : {}),
              }
            : { role_arn: text(values.get("role_arn")).trim() }),
        };
    try {
      saved.current = await save.mutateAsync(input);
      return { ok: true, message: t.saved };
    } catch (error) {
      return {
        ok: false,
        error: serverError(error, t, (e) => describe(e).reason),
      };
    }
  };

  return (
    <CreateEditPage
      key={`${formKey}:${savedKey}`}
      container="page"
      mode={{ kind: bucket ? "edit" : "create" }}
      scope={<Chip>{t.scope(tenantName)}</Chip>}
      fieldCount={count}
      submitLabel={bucket ? t.submitEdit : t.submitCreate}
      validate={validate}
      onSubmit={onSubmit}
      onCancel={() => {
        setMode(bucket?.auth_mode ?? "assume_role");
        setPublicEndpoint(bucket?.public_endpoint ?? "");
        setRoleArn(bucket?.role_arn ?? "");
        setBucketName(bucket?.bucket ?? "");
        setServiceAccount(bucket?.service_account ?? "");
        setFormKey((k) => k + 1);
      }}
      onSuccess={() => {
        if (saved.current) onSaved(saved.current);
        setFormKey((k) => k + 1);
      }}
      {...(locked ? { unavailable: { reason: t.needsWrite } } : {})}
      {...(navigationBlocker ? { navigationBlocker } : {})}
    >
      <CreateEditField name="auth_mode" required>
        <FieldLabel>{t.authModeLabel}</FieldLabel>
        <Select
          name="auth_mode"
          value={mode}
          disabled={locked}
          onValueChange={(v) => {
            if (
              v !== "static" &&
              v !== "assume_role" &&
              v !== "gcp_service_account"
            )
              return;
            setMode(v);
            // The role field mounts again with the saved value.
            setRoleArn(bucket?.role_arn ?? "");
          }}
        >
          <SelectTrigger />
          <SelectContent>
            <SelectItem value="assume_role">{t.authModeAssumeRole}</SelectItem>
            <SelectItem value="static">{t.authModeStatic}</SelectItem>
            <SelectItem value="gcp_service_account">{t.authModeGcp}</SelectItem>
          </SelectContent>
        </Select>
        <FieldDescription>{t.authModeHelp(mode)}</FieldDescription>
      </CreateEditField>

      <CreateEditField name="bucket" required readOnly={locked || hasContent}>
        <FieldLabel>{t.bucketLabel}</FieldLabel>
        <TextInput
          name="bucket"
          identifier
          autoComplete="off"
          inputMode="text"
          defaultValue={bucket?.bucket ?? ""}
          onValueChange={setBucketName}
        />
        <FieldDescription>
          {hasContent ? t.hasContent : t.bucketHelp}
        </FieldDescription>
      </CreateEditField>

      {gcp ? (
        <CreateEditField name="service_account" required readOnly={locked}>
          <FieldLabel>{t.serviceAccountLabel}</FieldLabel>
          <TextInput
            name="service_account"
            identifier
            autoComplete="off"
            inputMode="email"
            defaultValue={bucket?.service_account ?? ""}
            onValueChange={setServiceAccount}
          />
          <FieldDescription>{t.serviceAccountHelp}</FieldDescription>
        </CreateEditField>
      ) : null}

      {gcp ? null : (
        <CreateEditField name="region" required readOnly={locked}>
          <FieldLabel>{t.regionLabel}</FieldLabel>
          <TextInput
            name="region"
            identifier
            autoComplete="off"
            inputMode="text"
            defaultValue={bucket?.region ?? ""}
          />
          <FieldDescription>{t.regionHelp}</FieldDescription>
        </CreateEditField>
      )}

      {!static_ && !gcp ? (
        <CreateEditField name="role_arn" required readOnly={locked}>
          <FieldLabel>{t.roleArnLabel}</FieldLabel>
          <TextInput
            name="role_arn"
            identifier
            autoComplete="off"
            inputMode="text"
            defaultValue={bucket?.role_arn ?? ""}
            onValueChange={setRoleArn}
          />
          <FieldDescription>{t.roleArnHelp}</FieldDescription>
          {switching ? (
            <InlineAlert tone="info" insertion="dynamic">
              {t.switchNotice}
            </InlineAlert>
          ) : null}
        </CreateEditField>
      ) : null}

      {gcp ? null : (
        <>
          <CreateEditField name="endpoint" optional readOnly={locked}>
            <FieldLabel>{t.endpointLabel}</FieldLabel>
            <TextInput
              name="endpoint"
              identifier
              autoComplete="off"
              inputMode="url"
              defaultValue={bucket?.endpoint ?? ""}
            />
            <FieldDescription>{t.endpointHelp}</FieldDescription>
          </CreateEditField>

          <CreateEditField name="public_endpoint" optional readOnly={locked}>
            <FieldLabel>{t.publicEndpointLabel}</FieldLabel>
            <TextInput
              name="public_endpoint"
              identifier
              autoComplete="off"
              inputMode="url"
              defaultValue={bucket?.public_endpoint ?? ""}
              onValueChange={setPublicEndpoint}
            />
            <FieldDescription>{t.publicEndpointHelp}</FieldDescription>
            {publicEndpointUsesHttp(publicEndpoint) ? (
              <InlineAlert tone="warning" insertion="dynamic">
                {t.publicEndpointHttp}
              </InlineAlert>
            ) : null}
          </CreateEditField>

          <CreateEditField name="force_path_style">
            <Switch
              name="force_path_style"
              defaultChecked={bucket?.force_path_style === true}
              description={t.forcePathStyleHelp}
              disabled={locked}
            >
              {t.forcePathStyleLabel}
            </Switch>
          </CreateEditField>
        </>
      )}

      {static_ ? (
        <>
          <CreateEditField name="access_key_id" required readOnly={locked}>
            <FieldLabel>{t.accessKeyIdLabel}</FieldLabel>
            <TextInput
              name="access_key_id"
              identifier
              autoComplete="off"
              inputMode="text"
              defaultValue={bucket?.access_key_id ?? ""}
            />
            <FieldDescription>{t.accessKeyIdHelp}</FieldDescription>
          </CreateEditField>
          <CreateEditField name="secret_access_key" required disabled={locked}>
            <FieldLabel>{t.secretLabel}</FieldLabel>
            <SecretInput name="secret_access_key" />
            <FieldDescription>
              {bucket?.auth_mode === "static"
                ? `${t.secretSet} ${t.secretHelp}`
                : t.secretHelp}
            </FieldDescription>
          </CreateEditField>
        </>
      ) : null}
    </CreateEditPage>
  );
}
