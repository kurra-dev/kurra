import { useRef, useState, type ReactNode } from "react";

import { Chip } from "@/components/chip-scoped-label";
import {
  CreateEditDialog,
  CreateEditField,
  type CreateEditResult,
  type FormErrors,
} from "@/components/create-edit-form";
import { FieldDescription, FieldLabel } from "@/components/field";
import { NumberInput } from "@/components/number-input";
import { SecretInput } from "@/components/secret-input";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
} from "@/components/select";
import { Textarea } from "@/components/textarea";
import { TextInput } from "@/components/text-input";

import { APIError } from "../../lib/api";
import { useApiErrorCopy } from "../../lib/api-error-copy";
import {
  useCreateUpstreamCredential,
  useUpdateUpstreamCredential,
} from "../../lib/queries/registries";
import type {
  CredentialScheme,
  UpdateUpstreamCredentialInput,
  UpstreamCredential,
} from "../../lib/types-registries";
import {
  ALLOWED_UPSTREAMS_MAX,
  DESCRIPTION_MAX,
  NAME_MAX,
  RATE_LIMIT_MAX,
  SCHEMES,
  SCHEME_LABEL,
  SECRET_MAX,
  USERNAME_MAX,
  isScheme,
  parseAllowedUpstreams,
  rateLimitChange,
  validateAllowedUpstreams,
  validateBurst,
  validateDescription,
  validateName,
  validateRate,
  validateSecret,
  validateUsername,
} from "./credentials-model";

type RateLimit = NonNullable<UpstreamCredential["upstream_rate_limit"]>;
import {
  useCredentialsMessages,
  type CredentialsMessages,
} from "./credentials.messages";

const text = (v: FormDataEntryValue | null) => (typeof v === "string" ? v : "");

const secretLabel = (t: CredentialsMessages, scheme: CredentialScheme) =>
  scheme === "basic"
    ? t.secretLabelBasic
    : scheme === "bearer"
      ? t.secretLabelBearer
      : t.secretLabelRaw;

/**
 * A server refusal on the field it names: the failure title, then why. The wording is ours: the server's messages never
 * carry the value, but a secret's error is still replaced by our own text.
 */
function serverError(
  error: unknown,
  title: string,
  t: CredentialsMessages,
  reasonOf: (error: unknown) => string,
): { message: ReactNode; fields?: FormErrors } {
  const failed = (reason: string) => (
    <>
      {title} {reason}
    </>
  );
  if (!(error instanceof APIError)) return { message: failed(reasonOf(error)) };
  if (error.status === 404) return { message: failed(t.editGone) };
  if (error.status === 409)
    return {
      message: failed(reasonOf(error)),
      fields: { name: t.nameTaken },
    };
  if (error.status === 422 && error.details?.length) {
    const fields: Record<string, ReactNode> = {};
    for (const d of error.details) {
      const long = /at most/i.test(d.message);
      switch (d.field) {
        case "name":
          fields.name = long ? t.nameTooLong(NAME_MAX) : t.nameRequired;
          break;
        case "description":
          fields.description = t.descriptionTooLong(DESCRIPTION_MAX);
          break;
        case "scheme":
          fields.scheme = t.schemeInvalid;
          break;
        case "username":
          fields.username = long
            ? t.usernameTooLong(USERNAME_MAX)
            : t.usernameRequired;
          break;
        case "secret":
          fields.secret = long ? t.secretTooLong(SECRET_MAX) : t.secretRequired;
          break;
        case "allowed_upstreams":
          fields.allowed_upstreams = /required/i.test(d.message)
            ? t.allowedUpstreamsRequired
            : /at most/i.test(d.message)
              ? t.allowedUpstreamsTooMany(ALLOWED_UPSTREAMS_MAX)
              : t.allowedUpstreamsInvalid;
          break;
        case "upstream_rate_limit.requests_per_second":
          fields.upstream_rate_limit = t.rateLimitInvalid(RATE_LIMIT_MAX);
          break;
        case "upstream_rate_limit.burst":
          fields.upstream_rate_burst = t.burstInvalid(RATE_LIMIT_MAX);
          break;
      }
    }
    return {
      message: failed(reasonOf(error)),
      ...(Object.keys(fields).length ? { fields } : {}),
    };
  }
  return { message: failed(reasonOf(error)) };
}

const problemText = (t: CredentialsMessages) => ({
  name: (p: "required" | "too-long") =>
    p === "required" ? t.nameRequired : t.nameTooLong(NAME_MAX),
  username: (p: "required" | "too-long") =>
    p === "required" ? t.usernameRequired : t.usernameTooLong(USERNAME_MAX),
  secret: (p: "required" | "too-long") =>
    p === "required" ? t.secretRequired : t.secretTooLong(SECRET_MAX),
  allowedUpstreams: (p: "required" | "too-many" | "invalid") =>
    p === "required"
      ? t.allowedUpstreamsRequired
      : p === "too-many"
        ? t.allowedUpstreamsTooMany(ALLOWED_UPSTREAMS_MAX)
        : t.allowedUpstreamsInvalid,
});

/** The rate limit fields' errors, for validate. */
function rateLimitErrors(
  t: CredentialsMessages,
  values: FormData,
  errors: Record<string, ReactNode>,
) {
  const rate = text(values.get("upstream_rate_limit"));
  if (validateRate(rate))
    errors.upstream_rate_limit = t.rateLimitInvalid(RATE_LIMIT_MAX);
  const burst = validateBurst(text(values.get("upstream_rate_burst")), rate);
  if (burst)
    errors.upstream_rate_burst =
      burst === "required" ? t.burstNeedsRate : t.burstInvalid(RATE_LIMIT_MAX);
}

/** The credential's upstream rate limit: a rate and a burst, both empty for none. */
function RateLimitFields({ limit }: { limit?: RateLimit | undefined }) {
  const t = useCredentialsMessages();
  return (
    <>
      <CreateEditField name="upstream_rate_limit">
        <FieldLabel>{t.rateLimitLabel}</FieldLabel>
        <NumberInput
          name="upstream_rate_limit"
          defaultValue={limit?.requests_per_second ?? null}
          min={0}
          max={RATE_LIMIT_MAX}
          decimals={2}
          unit={t.rateLimitUnit}
        />
        <FieldDescription>{t.rateLimitHelp}</FieldDescription>
      </CreateEditField>
      <CreateEditField name="upstream_rate_burst">
        <FieldLabel>{t.burstLabel}</FieldLabel>
        <NumberInput
          name="upstream_rate_burst"
          defaultValue={limit?.burst ?? null}
          min={1}
          max={RATE_LIMIT_MAX}
          unit={t.burstUnit}
        />
        <FieldDescription>{t.burstHelp(RATE_LIMIT_MAX)}</FieldDescription>
      </CreateEditField>
    </>
  );
}

function SchemeSelect({
  value,
  onChange,
}: {
  value: CredentialScheme;
  onChange: (next: CredentialScheme) => void;
}) {
  const t = useCredentialsMessages();
  return (
    <CreateEditField name="scheme" required>
      <FieldLabel>{t.schemeLabel}</FieldLabel>
      <Select
        name="scheme"
        value={value}
        onValueChange={(v) => {
          if (v && isScheme(v)) onChange(v);
        }}
      >
        <SelectTrigger />
        <SelectContent>
          {SCHEMES.map((s) => (
            <SelectItem key={s} value={s}>
              {SCHEME_LABEL[s]}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
      <FieldDescription>{t.schemeHelp[value]}</FieldDescription>
    </CreateEditField>
  );
}

export interface CreateCredentialDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  tenantId: string;
  tenantName: string;
  /** The new credential, after the dialog has closed. */
  onCreated: (created: UpstreamCredential) => void;
}

/** Add: five controls at most, so a dialog. The secret is a masked entry and is sent once, then dropped. */
export function CreateCredentialDialog({
  open,
  onOpenChange,
  tenantId,
  tenantName,
  onCreated,
}: CreateCredentialDialogProps) {
  const t = useCredentialsMessages();
  const errorCopy = useApiErrorCopy();
  const problem = problemText(t);
  const reasonOf = (e: unknown) => errorCopy(e).reason;
  const create = useCreateUpstreamCredential(tenantId);
  const [scheme, setScheme] = useState<CredentialScheme>("bearer");
  const created = useRef<UpstreamCredential | null>(null);

  const validate = (values: FormData): FormErrors => {
    const errors: Record<string, ReactNode> = {};
    const name = validateName(text(values.get("name")));
    if (name) errors.name = problem.name(name);
    if (validateDescription(text(values.get("description"))))
      errors.description = t.descriptionTooLong(DESCRIPTION_MAX);
    const username = validateUsername(scheme, text(values.get("username")));
    if (username) errors.username = problem.username(username);
    const secret = validateSecret(text(values.get("secret")));
    if (secret) errors.secret = problem.secret(secret);
    const allowed = validateAllowedUpstreams(
      parseAllowedUpstreams(text(values.get("allowed_upstreams"))),
    );
    if (allowed) errors.allowed_upstreams = problem.allowedUpstreams(allowed);
    rateLimitErrors(t, values, errors);
    return errors;
  };

  const onSubmit = async (values: FormData): Promise<CreateEditResult> => {
    const name = text(values.get("name")).trim();
    const description = text(values.get("description")).trim();
    const rateLimit = rateLimitChange(
      undefined,
      text(values.get("upstream_rate_limit")),
      text(values.get("upstream_rate_burst")),
    );
    try {
      const row = await create.mutateAsync({
        name,
        scheme,
        secret: text(values.get("secret")),
        allowed_upstreams: parseAllowedUpstreams(
          text(values.get("allowed_upstreams")),
        ),
        ...(description ? { description } : {}),
        ...(scheme === "basic"
          ? { username: text(values.get("username")).trim() }
          : {}),
        ...(rateLimit ? { upstream_rate_limit: rateLimit } : {}),
      });
      created.current = row;
      return { ok: true, message: t.added(row.name) };
    } catch (error) {
      return {
        ok: false,
        error: serverError(error, t.addFailed, t, reasonOf),
      };
    }
  };

  return (
    <CreateEditDialog
      open={open}
      onOpenChange={(next) => {
        if (!next) setScheme("bearer");
        onOpenChange(next);
      }}
      title={t.addTitle}
      description={t.addDescription}
      scope={<Chip>{t.scope(tenantName)}</Chip>}
      fieldCount={8}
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
        <TextInput name="name" autoComplete="off" inputMode="text" />
        <FieldDescription>{t.nameHelp}</FieldDescription>
      </CreateEditField>

      <CreateEditField name="description">
        <FieldLabel>{t.descriptionLabel}</FieldLabel>
        <TextInput name="description" autoComplete="off" inputMode="text" />
        <FieldDescription>{t.descriptionHelp}</FieldDescription>
      </CreateEditField>

      <SchemeSelect value={scheme} onChange={setScheme} />

      {scheme === "basic" ? (
        <CreateEditField name="username" required>
          <FieldLabel>{t.usernameLabel}</FieldLabel>
          <TextInput
            name="username"
            identifier
            autoComplete="off"
            inputMode="text"
          />
          <FieldDescription>{t.usernameHelp}</FieldDescription>
        </CreateEditField>
      ) : null}

      <CreateEditField name="secret" required>
        <FieldLabel>{secretLabel(t, scheme)}</FieldLabel>
        <SecretInput name="secret" />
        <FieldDescription>{t.secretHelp}</FieldDescription>
      </CreateEditField>

      <CreateEditField name="allowed_upstreams" required>
        <FieldLabel>{t.allowedUpstreamsLabel}</FieldLabel>
        <Textarea name="allowed_upstreams" spellCheck={false} />
        <FieldDescription>{t.allowedUpstreamsHelp}</FieldDescription>
      </CreateEditField>

      <RateLimitFields />
    </CreateEditDialog>
  );
}

export interface EditCredentialDialogProps {
  credential: UpstreamCredential;
  tenantId: string;
  tenantName: string;
  onClose: () => void;
  onSaved: (credential: UpstreamCredential) => void;
}

/**
 * Edit: name, description, scheme, username and allowed upstreams, plus an optional secret that must accompany adding
 * or changing an allowed upstream. Only changed fields are sent.
 */
export function EditCredentialDialog({
  credential,
  tenantId,
  tenantName,
  onClose,
  onSaved,
}: EditCredentialDialogProps) {
  const t = useCredentialsMessages();
  const errorCopy = useApiErrorCopy();
  const problem = problemText(t);
  const reasonOf = (e: unknown) => errorCopy(e).reason;
  const update = useUpdateUpstreamCredential(tenantId);
  const [scheme, setScheme] = useState<CredentialScheme>(
    isScheme(credential.scheme) ? credential.scheme : "bearer",
  );
  const saved = useRef<UpstreamCredential | null>(null);

  const validate = (values: FormData): FormErrors => {
    const errors: Record<string, ReactNode> = {};
    const name = validateName(text(values.get("name")));
    if (name) errors.name = problem.name(name);
    if (validateDescription(text(values.get("description"))))
      errors.description = t.descriptionTooLong(DESCRIPTION_MAX);
    const username = validateUsername(scheme, text(values.get("username")));
    if (username) errors.username = problem.username(username);
    const allowed = validateAllowedUpstreams(
      parseAllowedUpstreams(text(values.get("allowed_upstreams"))),
    );
    if (allowed) errors.allowed_upstreams = problem.allowedUpstreams(allowed);
    const secret = text(values.get("secret"));
    if (secret) {
      const found = validateSecret(secret);
      if (found) errors.secret = problem.secret(found);
    }
    rateLimitErrors(t, values, errors);
    return errors;
  };

  const onSubmit = async (values: FormData): Promise<CreateEditResult> => {
    const input: UpdateUpstreamCredentialInput = {};
    const allowed = parseAllowedUpstreams(
      text(values.get("allowed_upstreams")),
    );
    if (
      [...allowed].sort().join("\n") !==
      [...credential.allowed_upstreams].sort().join("\n")
    )
      input.allowed_upstreams = allowed;
    const secret = text(values.get("secret"));
    if (secret) input.secret = secret;
    const name = text(values.get("name")).trim();
    if (name !== credential.name) input.name = name;
    const description = text(values.get("description")).trim();
    if (description !== (credential.description ?? ""))
      input.description = description;
    if (scheme !== credential.scheme) input.scheme = scheme;
    const username =
      scheme === "basic" ? text(values.get("username")).trim() : "";
    if (username !== (credential.username ?? "")) input.username = username;
    const rateLimit = rateLimitChange(
      credential.upstream_rate_limit,
      text(values.get("upstream_rate_limit")),
      text(values.get("upstream_rate_burst")),
    );
    if (rateLimit !== undefined) input.upstream_rate_limit = rateLimit;
    if (Object.keys(input).length === 0)
      return { ok: false, error: { message: t.editNothing } };
    try {
      const row = await update.mutateAsync({ id: credential.id, input });
      saved.current = row;
      return { ok: true, message: t.edited(row.name) };
    } catch (error) {
      return {
        ok: false,
        error: serverError(error, t.editFailed, t, reasonOf),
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
      title={t.editTitle(credential.name)}
      description={t.editDescription}
      scope={<Chip>{t.scope(tenantName)}</Chip>}
      fieldCount={8}
      submitLabel={t.editSubmit}
      validate={validate}
      onSubmit={onSubmit}
      onSuccess={() => {
        if (saved.current) onSaved(saved.current);
      }}
      size="lg"
    >
      <CreateEditField name="name" required>
        <FieldLabel>{t.nameLabel}</FieldLabel>
        <TextInput
          name="name"
          defaultValue={credential.name}
          autoComplete="off"
          inputMode="text"
        />
        <FieldDescription>{t.nameHelp}</FieldDescription>
      </CreateEditField>

      <CreateEditField name="description">
        <FieldLabel>{t.descriptionLabel}</FieldLabel>
        <TextInput
          name="description"
          defaultValue={credential.description ?? ""}
          autoComplete="off"
          inputMode="text"
        />
        <FieldDescription>{t.descriptionHelp}</FieldDescription>
      </CreateEditField>

      <SchemeSelect value={scheme} onChange={setScheme} />

      {scheme === "basic" ? (
        <CreateEditField name="username" required>
          <FieldLabel>{t.usernameLabel}</FieldLabel>
          <TextInput
            name="username"
            identifier
            defaultValue={credential.username ?? ""}
            autoComplete="off"
            inputMode="text"
          />
          <FieldDescription>{t.usernameHelp}</FieldDescription>
        </CreateEditField>
      ) : null}

      <CreateEditField name="allowed_upstreams" required>
        <FieldLabel>{t.allowedUpstreamsLabel}</FieldLabel>
        <Textarea
          name="allowed_upstreams"
          spellCheck={false}
          defaultValue={credential.allowed_upstreams.join("\n")}
        />
        <FieldDescription>{t.allowedUpstreamsHelp}</FieldDescription>
      </CreateEditField>

      <CreateEditField name="secret">
        <FieldLabel>{t.allowedUpstreamsSecretLabel}</FieldLabel>
        <SecretInput name="secret" />
        <FieldDescription>{t.allowedUpstreamsSecretHelp}</FieldDescription>
      </CreateEditField>

      <RateLimitFields limit={credential.upstream_rate_limit} />
    </CreateEditDialog>
  );
}

export interface RotateSecretDialogProps {
  credential: UpstreamCredential;
  tenantId: string;
  tenantName: string;
  /** How many mirrors use it. */
  usedBy: number;
  onClose: () => void;
  onRotated: (credential: UpstreamCredential) => void;
}

/** Rotate: one masked entry. The old secret is discarded server side; nothing of either is shown or kept here. */
export function RotateSecretDialog({
  credential,
  tenantId,
  tenantName,
  usedBy,
  onClose,
  onRotated,
}: RotateSecretDialogProps) {
  const t = useCredentialsMessages();
  const errorCopy = useApiErrorCopy();
  const problem = problemText(t);
  const reasonOf = (e: unknown) => errorCopy(e).reason;
  const update = useUpdateUpstreamCredential(tenantId);
  const done = useRef<UpstreamCredential | null>(null);

  const validate = (values: FormData): FormErrors => {
    const found = validateSecret(text(values.get("secret")));
    return found ? { secret: problem.secret(found) } : {};
  };

  const onSubmit = async (values: FormData): Promise<CreateEditResult> => {
    try {
      done.current = await update.mutateAsync({
        id: credential.id,
        input: { secret: text(values.get("secret")) },
      });
      return { ok: true, message: t.rotated(credential.name) };
    } catch (error) {
      return {
        ok: false,
        error: serverError(error, t.rotateFailed, t, reasonOf),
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
      title={t.rotateTitle(credential.name)}
      description={t.rotateDescription(usedBy)}
      scope={<Chip>{t.scope(tenantName)}</Chip>}
      fieldCount={1}
      submitLabel={t.rotateSubmit}
      validate={validate}
      onSubmit={onSubmit}
      onSuccess={() => {
        if (done.current) onRotated(done.current);
      }}
    >
      <CreateEditField name="secret" required>
        <FieldLabel>{t.rotateSecretLabel}</FieldLabel>
        <SecretInput name="secret" />
        <FieldDescription>{t.secretHelp}</FieldDescription>
      </CreateEditField>
      <p className="m-0 text-small text-fg-muted">{t.auditNote}</p>
    </CreateEditDialog>
  );
}
