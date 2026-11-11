import { useRef, useState, type ReactNode } from "react";
import { Trans } from "@lingui/react/macro";

import { Chip } from "@/components/chip-scoped-label";
import { ConfirmDialog, ConfirmName } from "@/components/confirm-dialog";
import {
  CreateEditDialog,
  CreateEditField,
  type CreateEditResult,
  type FormErrors,
} from "@/components/create-edit-form";
import { FieldDescription, FieldLabel } from "@/components/field";
import { InlineAlert } from "@/components/inline-alert";
import { SecretInput } from "@/components/secret-input";
import { Textarea } from "@/components/textarea";
import { TextInput } from "@/components/text-input";
import { useToast } from "@/components/toast";

import { APIError } from "../../../lib/api";
import { useApiErrorCopy } from "../../../lib/api-error-copy";
import {
  useCreateSsoConnection,
  useDeleteSsoConnection,
  useRotateSsoSecret,
  useUpdateSsoConnection,
} from "../../../lib/queries/sso";
import type {
  CreateSsoConnectionBody,
  SsoConnection,
  SsoProtocol,
  UpdateSsoConnectionBody,
} from "../../../lib/types-sso";
import {
  DEFAULT_SCOPES,
  parseScopes,
  serverFields,
  validateConnection,
  type ConnectionFormValues,
} from "./sso-model";
import { useSsoMessages, type SsoMessages } from "./sso.messages";

const text = (v: FormDataEntryValue | null) => (typeof v === "string" ? v : "");

/** The form's values as the model validates them. */
function readForm(
  values: FormData,
  protocol: SsoProtocol,
): ConnectionFormValues {
  return {
    protocol,
    name: text(values.get("name")),
    oidc_issuer: text(values.get("oidc_issuer")),
    oidc_client_id: text(values.get("oidc_client_id")),
    oidc_client_secret: text(values.get("oidc_client_secret")),
    oidc_scopes: text(values.get("oidc_scopes")),
    saml_idp_metadata_xml: text(values.get("saml_idp_metadata_xml")),
    saml_idp_sso_url: text(values.get("saml_idp_sso_url")),
    saml_idp_entity_id: text(values.get("saml_idp_entity_id")),
    saml_idp_cert_pem: text(values.get("saml_idp_cert_pem")),
    saml_sp_entity_id: text(values.get("saml_sp_entity_id")),
  };
}

const connectionProblems = (
  t: SsoMessages,
  v: ConnectionFormValues,
  needSecret: boolean,
): FormErrors => {
  const out: Record<string, ReactNode> = {};
  for (const [field, problem] of Object.entries(
    validateConnection(v, needSecret),
  ))
    out[field] = t.problems[problem];
  return out;
};

/** The fields of one protocol, with the values a connection already has. */
function ProtocolFields({
  protocol,
  connection,
}: {
  protocol: SsoProtocol;
  connection?: SsoConnection;
}) {
  const t = useSsoMessages();
  if (protocol === "oidc")
    return (
      <>
        <CreateEditField name="oidc_issuer" required>
          <FieldLabel>{t.issuerLabel}</FieldLabel>
          <TextInput
            name="oidc_issuer"
            inputMode="url"
            autoComplete="off"
            defaultValue={connection?.oidc_issuer ?? ""}
          />
          <FieldDescription>{t.issuerHelp}</FieldDescription>
        </CreateEditField>
        <CreateEditField name="oidc_client_id" required>
          <FieldLabel>{t.clientIdLabel}</FieldLabel>
          <TextInput
            name="oidc_client_id"
            autoComplete="off"
            identifier
            inputMode="text"
            defaultValue={connection?.oidc_client_id ?? ""}
          />
        </CreateEditField>
        {connection ? null : (
          <CreateEditField name="oidc_client_secret" required>
            <FieldLabel>{t.clientSecretLabel}</FieldLabel>
            <SecretInput name="oidc_client_secret" />
            <FieldDescription>{t.clientSecretHelp}</FieldDescription>
          </CreateEditField>
        )}
        <CreateEditField name="oidc_scopes">
          <FieldLabel>{t.scopesLabel}</FieldLabel>
          <TextInput
            name="oidc_scopes"
            autoComplete="off"
            identifier
            inputMode="text"
            defaultValue={(connection?.oidc_scopes ?? [DEFAULT_SCOPES]).join(
              " ",
            )}
          />
          <FieldDescription>{t.scopesHelp}</FieldDescription>
        </CreateEditField>
      </>
    );
  return (
    <>
      {connection ? null : (
        <CreateEditField name="saml_idp_metadata_xml">
          <FieldLabel>{t.metadataLabel}</FieldLabel>
          <Textarea name="saml_idp_metadata_xml" spellCheck={false} />
          <FieldDescription>{t.metadataHelp}</FieldDescription>
        </CreateEditField>
      )}
      <CreateEditField name="saml_idp_sso_url" required={!!connection}>
        <FieldLabel>{t.samlUrlLabel}</FieldLabel>
        <TextInput
          name="saml_idp_sso_url"
          inputMode="url"
          autoComplete="off"
          defaultValue={connection?.saml_idp_sso_url ?? ""}
        />
      </CreateEditField>
      <CreateEditField name="saml_idp_entity_id" required={!!connection}>
        <FieldLabel>{t.samlEntityLabel}</FieldLabel>
        <TextInput
          name="saml_idp_entity_id"
          autoComplete="off"
          identifier
          inputMode="text"
          defaultValue={connection?.saml_idp_entity_id ?? ""}
        />
      </CreateEditField>
      <CreateEditField name="saml_idp_cert_pem" required={!!connection}>
        <FieldLabel>{t.samlCertLabel}</FieldLabel>
        <Textarea
          name="saml_idp_cert_pem"
          spellCheck={false}
          defaultValue={connection?.saml_idp_cert_pem ?? ""}
        />
        <FieldDescription>{t.samlCertHelp}</FieldDescription>
      </CreateEditField>
      {connection ? (
        <CreateEditField name="saml_sp_entity_id">
          <FieldLabel>{t.samlSpEntityLabel}</FieldLabel>
          <TextInput
            name="saml_sp_entity_id"
            autoComplete="off"
            identifier
            inputMode="text"
            defaultValue={connection.saml_sp_entity_id ?? ""}
          />
          <FieldDescription>{t.samlSpEntityHelp}</FieldDescription>
        </CreateEditField>
      ) : null}
    </>
  );
}

export interface AddConnectionDialogProps {
  orgId: string;
  orgName: string;
  /** The protocol the connection uses: the fields differ per protocol. */
  protocol: SsoProtocol;
  onClose: () => void;
  /** The new connection, after the dialog has closed. */
  onCreated: (created: SsoConnection) => void;
}

/** Add: what the provider gave; the fields differ per protocol. The secret is sent once and never read back. */
export function AddConnectionDialog({
  orgId,
  orgName,
  protocol,
  onClose,
  onCreated,
}: AddConnectionDialogProps) {
  const t = useSsoMessages();
  const errorCopy = useApiErrorCopy();
  const create = useCreateSsoConnection(orgId);
  const created = useRef<SsoConnection | null>(null);

  const validate = (values: FormData): FormErrors =>
    connectionProblems(t, readForm(values, protocol), true);

  const onSubmit = async (values: FormData): Promise<CreateEditResult> => {
    const v = readForm(values, protocol);
    const body: CreateSsoConnectionBody =
      protocol === "oidc"
        ? {
            protocol,
            name: v.name.trim(),
            oidc_issuer: v.oidc_issuer.trim(),
            oidc_client_id: v.oidc_client_id.trim(),
            oidc_client_secret: v.oidc_client_secret,
            oidc_scopes: parseScopes(v.oidc_scopes),
          }
        : {
            protocol,
            name: v.name.trim(),
            ...(v.saml_idp_metadata_xml.trim()
              ? { saml_idp_metadata_xml: v.saml_idp_metadata_xml }
              : {}),
            saml_idp_sso_url: v.saml_idp_sso_url.trim(),
            saml_idp_entity_id: v.saml_idp_entity_id.trim(),
            saml_idp_cert_pem: v.saml_idp_cert_pem.trim(),
            ...(v.saml_sp_entity_id.trim()
              ? { saml_sp_entity_id: v.saml_sp_entity_id.trim() }
              : {}),
          };
    try {
      const row = await create.mutateAsync(body);
      created.current = row;
      return { ok: true, message: t.added(row.name) };
    } catch (error) {
      return {
        ok: false,
        error: {
          message: (
            <>
              {t.addFailed} {errorCopy(error).reason}
            </>
          ),
          fields: serverFields(error),
        },
      };
    }
  };

  return (
    <CreateEditDialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      title={protocol === "oidc" ? t.addTitleOidc : t.addTitleSaml}
      description={t.addDescription}
      scope={<Chip>{t.scope(orgName)}</Chip>}
      fieldCount={5}
      submitLabel={t.addSubmit}
      validate={validate}
      onSubmit={onSubmit}
      onSuccess={() => {
        if (created.current) onCreated(created.current);
      }}
      size="lg"
    >
      <CreateEditField name="name" required>
        <FieldLabel>{t.nameLabel}</FieldLabel>
        <TextInput name="name" autoComplete="off" />
        <FieldDescription>{t.nameHelp}</FieldDescription>
      </CreateEditField>
      <ProtocolFields protocol={protocol} />
    </CreateEditDialog>
  );
}

export interface EditConnectionDialogProps {
  orgId: string;
  orgName: string;
  connection: SsoConnection;
  onClose: () => void;
}

/**
 * Edit: the name and how kurra reaches the provider. The protocol and the client secret do not change here (the secret
 * has its own dialog).
 */
export function EditConnectionDialog({
  orgId,
  orgName,
  connection,
  onClose,
}: EditConnectionDialogProps) {
  const t = useSsoMessages();
  const errorCopy = useApiErrorCopy();
  const update = useUpdateSsoConnection(orgId);

  const validate = (values: FormData): FormErrors =>
    connectionProblems(t, readForm(values, connection.protocol), false);

  const onSubmit = async (values: FormData): Promise<CreateEditResult> => {
    const v = readForm(values, connection.protocol);
    const body: UpdateSsoConnectionBody = {};
    if (v.name.trim() !== connection.name) body.name = v.name.trim();
    if (connection.protocol === "oidc") {
      if (v.oidc_issuer.trim() !== (connection.oidc_issuer ?? ""))
        body.oidc_issuer = v.oidc_issuer.trim();
      if (v.oidc_client_id.trim() !== (connection.oidc_client_id ?? ""))
        body.oidc_client_id = v.oidc_client_id.trim();
      const scopes = parseScopes(v.oidc_scopes);
      if (scopes.join(" ") !== (connection.oidc_scopes ?? []).join(" "))
        body.oidc_scopes = scopes;
    } else {
      if (v.saml_idp_sso_url.trim() !== (connection.saml_idp_sso_url ?? ""))
        body.saml_idp_sso_url = v.saml_idp_sso_url.trim();
      if (v.saml_idp_entity_id.trim() !== (connection.saml_idp_entity_id ?? ""))
        body.saml_idp_entity_id = v.saml_idp_entity_id.trim();
      if (
        v.saml_idp_cert_pem.trim() !==
        (connection.saml_idp_cert_pem ?? "").trim()
      )
        body.saml_idp_cert_pem = v.saml_idp_cert_pem.trim();
      if (v.saml_sp_entity_id.trim() !== (connection.saml_sp_entity_id ?? ""))
        body.saml_sp_entity_id = v.saml_sp_entity_id.trim();
    }
    if (Object.keys(body).length === 0)
      return { ok: false, error: { message: t.editNothing } };
    try {
      const row = await update.mutateAsync({ id: connection.id, body });
      return { ok: true, message: t.edited(row.name) };
    } catch (error) {
      const fields = serverFields(error);
      const gone = error instanceof APIError && error.status === 404;
      return {
        ok: false,
        error: {
          message: (
            <>
              {t.editFailed} {gone ? t.gone : errorCopy(error).reason}
            </>
          ),
          fields,
        },
      };
    }
  };

  return (
    <CreateEditDialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      mode={{ kind: "edit" }}
      title={t.editTitle(connection.name)}
      description={t.editDescription}
      scope={<Chip>{t.scope(orgName)}</Chip>}
      fieldCount={connection.protocol === "oidc" ? 4 : 5}
      submitLabel={t.editSubmit}
      validate={validate}
      onSubmit={onSubmit}
      size="lg"
    >
      <CreateEditField name="name" required>
        <FieldLabel>{t.nameLabel}</FieldLabel>
        <TextInput
          name="name"
          autoComplete="off"
          defaultValue={connection.name}
        />
      </CreateEditField>
      <ProtocolFields protocol={connection.protocol} connection={connection} />
    </CreateEditDialog>
  );
}

export interface RotateSecretDialogProps {
  orgId: string;
  orgName: string;
  connection: SsoConnection;
  onClose: () => void;
}

/** Replace the client secret. The new value is sent once, held by nothing afterwards, and never shown again. */
export function RotateSecretDialog({
  orgId,
  orgName,
  connection,
  onClose,
}: RotateSecretDialogProps) {
  const t = useSsoMessages();
  const errorCopy = useApiErrorCopy();
  const rotate = useRotateSsoSecret(orgId);

  const validate = (values: FormData): FormErrors =>
    text(values.get("oidc_client_secret")) === ""
      ? { oidc_client_secret: t.problems["secret-required"] }
      : {};

  const onSubmit = async (values: FormData): Promise<CreateEditResult> => {
    try {
      await rotate.mutateAsync({
        id: connection.id,
        secret: text(values.get("oidc_client_secret")),
      });
      return { ok: true, message: t.secretReplaced(connection.name) };
    } catch (error) {
      return {
        ok: false,
        error: {
          message: (
            <>
              {t.secretFailed}{" "}
              {error instanceof APIError && error.status === 404
                ? t.gone
                : errorCopy(error).reason}
            </>
          ),
          fields: serverFields(error),
        },
      };
    }
  };

  return (
    <CreateEditDialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      title={t.secretTitle(connection.name)}
      description={t.secretDescription}
      scope={<Chip>{t.scope(orgName)}</Chip>}
      fieldCount={1}
      submitLabel={t.secretSubmit}
      validate={validate}
      onSubmit={onSubmit}
      size="lg"
    >
      <CreateEditField name="oidc_client_secret" required>
        <FieldLabel>{t.secretNewLabel}</FieldLabel>
        <SecretInput name="oidc_client_secret" />
        <FieldDescription>{t.clientSecretHelp}</FieldDescription>
      </CreateEditField>
      <p className="m-0 text-small text-fg-muted">{t.secretAudit}</p>
    </CreateEditDialog>
  );
}

export interface DeleteConnectionDialogProps {
  orgId: string;
  orgName: string;
  connection: SsoConnection;
  onClose: () => void;
  onDone: () => void;
}

/** Delete: typed name, with what happens to the people it already gave access. */
export function DeleteConnectionDialog({
  orgId,
  orgName,
  connection,
  onClose,
  onDone,
}: DeleteConnectionDialogProps) {
  const t = useSsoMessages();
  const errorCopy = useApiErrorCopy();
  const toast = useToast();
  const remove = useDeleteSsoConnection(orgId);
  const [error, setError] = useState<ReactNode>(null);
  const name = connection.name;
  return (
    <ConfirmDialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      title={t.deleteTitle(name)}
      scope={<Chip>{t.scope(orgName)}</Chip>}
      effect={
        <Trans
          id="org-settings.sso.delete-effect"
          comment="Effect line of the delete connection confirmation. The placeholder is the name of the connection, shown in bold."
        >
          This permanently deletes the single sign-on connection{" "}
          <ConfirmName className="font-semibold">{name}</ConfirmName>.
        </Trans>
      }
      consequences={[
        t.deleteConsequenceSignIn,
        t.deleteConsequenceRules,
        t.deleteConsequenceAccess,
        t.deleteConsequenceAudit,
      ]}
      clientImpact={t.deleteClientImpact}
      confirmLabel={t.deleteConfirm}
      target={{ kind: "single", name }}
      typed="always"
      showMatchStatus={false}
      impact={{
        tenantCount: 1,
        cachedItemCount: 0,
        credentialLastUsedAt: null,
      }}
      error={
        error ? (
          <InlineAlert tone="error" insertion="dynamic">
            {error}
          </InlineAlert>
        ) : null
      }
      onError={(e) =>
        setError(
          <>
            {t.deleteFailed(name)} {errorCopy(e).reason}
          </>,
        )
      }
      onConfirm={async () => {
        await remove.mutateAsync(connection.id);
        toast.success(t.deleted(name));
        onDone();
      }}
    />
  );
}
